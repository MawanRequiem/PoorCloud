package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"localcloud/engine/runtimes"
)

func TestAppRuntimeCatalogAndCandidates(t *testing.T) {
	app := NewApp()
	catalog, err := app.ListRuntimeCatalog()
	if err != nil {
		t.Fatalf("ListRuntimeCatalog failed: %v", err)
	}
	if len(catalog) == 0 {
		t.Fatal("expected non-empty runtime catalog")
	}

	candidates := app.ListRuntimeCandidates()
	// Candidates may be 0 if no runtimes in PATH or >0, but call must not panic or error
	for _, c := range candidates {
		if c.Product == "" || c.Version == "" {
			t.Errorf("incomplete candidate: %+v", c)
		}
	}
}

func TestAppInstallRuntimeAndRemove(t *testing.T) {
	tempStorage := t.TempDir()
	mgr, err := runtimes.NewManager(filepath.Join(tempStorage, "runtimes"))
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	runtimes.SetDefaultManagerForTesting(mgr)

	app := NewApp()

	// 1. Try to install unknown or unsupported runtime
	if _, err := app.InstallRuntime("unknown-runtime-id"); err == nil {
		t.Fatal("expected error on unknown runtime ID")
	}

	// 2. Setup mock server and catalog entry for host platform
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	script := "#!/bin/sh\necho 'appmock v1.0.0'\n"
	if runtime.GOOS == "windows" {
		script = "@echo appmock v1.0.0\r\n"
	}
	execName := "bin/appmock"
	if runtime.GOOS == "windows" {
		execName = "appmock.cmd"
	}

	hdr := &tar.Header{
		Name:     "root/" + execName,
		Mode:     0755,
		Size:     int64(len(script)),
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(script)); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gw.Close()

	h := sha256.Sum256(buf.Bytes())
	digest := hex.EncodeToString(h[:])

	var block atomic.Bool
	entered := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if block.Load() {
			entered <- struct{}{}
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(buf.Bytes())
	}))
	defer server.Close()

	parsed, _ := url.Parse(server.URL)
	catalogID := fmt.Sprintf("app-mock-1.0.0-%s-%s", runtime.GOOS, runtime.GOARCH)

	mockCatalog := runtimes.CatalogEntry{
		ID:                     catalogID,
		Product:                "appmock",
		Version:                "1.0.0",
		OS:                     runtime.GOOS,
		Arch:                   runtime.GOARCH,
		URL:                    server.URL + "/appmock.tar.gz",
		PermittedRedirectHosts: []string{parsed.Host},
		Format:                 "tar.gz",
		StripComponents:        1,
		MaxCompressedBytes:     10 * 1024 * 1024,
		MaxExtractedBytes:      10 * 1024 * 1024,
		MaxFileCount:           50,
		ExpectedSHA256:         digest,
		RelativeExecutable:     execName,
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `appmock v1\.0\.0`,
		VerifiedDate:           "2026-09-13",
	}
	runtimes.StaticCatalog = append(runtimes.StaticCatalog, mockCatalog)
	t.Cleanup(func() {
		runtimes.StaticCatalog = runtimes.StaticCatalog[:len(runtimes.StaticCatalog)-1]
		runtimes.SetDefaultManagerForTesting(nil)
	})
	mgr.SetDownloadOptions(runtimes.DownloadOptions{HTTPClient: server.Client()})

	// Start installation
	op, err := app.InstallRuntime(catalogID)
	if err != nil {
		t.Fatalf("InstallRuntime failed: %v", err)
	}
	if op.Kind != "install_runtime" || op.Status != "running" {
		t.Fatalf("unexpected operation state: %+v", op)
	}

	// Wait for background install goroutine
	deadline := time.Now().Add(5 * time.Second)
	installed := false
	for time.Now().Before(deadline) {
		catalog, err := app.ListRuntimeCatalog()
		if err == nil {
			for _, item := range catalog {
				if item.CatalogEntry.ID == catalogID && item.Installed {
					installed = true
					break
				}
			}
		}
		if installed {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if !installed {
		t.Fatal("runtime installation did not complete within timeout")
	}
	if op.Status != "running" || op.Phase != "installing" {
		t.Fatalf("background installation mutated the returned admission snapshot: %+v", op)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		state, err := app.GetOperation(op.ID)
		if err != nil {
			t.Fatal(err)
		}
		if state.Status == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("operation did not finish: %+v", state)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Remove runtime
	if err := app.RemoveManagedRuntime(catalogID); err != nil {
		t.Fatalf("RemoveManagedRuntime failed: %v", err)
	}

	catalogAfter, _ := app.ListRuntimeCatalog()
	for _, item := range catalogAfter {
		if item.CatalogEntry.ID == catalogID && item.Installed {
			t.Fatal("expected runtime to be uninstalled after removal")
		}
	}
	block.Store(true)
	canceling, err := app.InstallRuntime(catalogID)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not start")
	}
	if _, err := app.InstallRuntime(catalogID); err == nil {
		t.Fatal("duplicate installation admitted")
	}
	if err := app.CancelOperation(canceling.ID); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		state, err := app.GetOperation(canceling.ID)
		if err != nil {
			t.Fatal(err)
		}
		if state.Status == "canceled" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("canceled install did not finish: %+v", state)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := mgr.AcquireRuntimeLease(catalogID); err == nil {
		t.Fatal("canceled runtime became active")
	}
}
