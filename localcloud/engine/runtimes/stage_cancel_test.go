package runtimes

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestInstallPreCanceledContextDoesNotStartDownload(t *testing.T) {
	catalogID := supportedLocalCatalogID(t)
	storageDir := t.TempDir()
	mgr, err := NewManager(storageDir)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	receipt, err := mgr.InstallRuntime(ctx, catalogID)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("InstallRuntime error = %v, want context cancellation", err)
	}
	if receipt != nil {
		t.Fatalf("InstallRuntime receipt = %#v, want nil", receipt)
	}
	if _, err := os.Stat(filepath.Join(storageDir, catalogID)); !os.IsNotExist(err) {
		t.Fatalf("runtime was created; stat error = %v", err)
	}
}

func TestInstallStorageRootReplacedByFilePreservesBlocker(t *testing.T) {
	catalogID := supportedLocalCatalogID(t)
	storageDir := filepath.Join(t.TempDir(), "runtimes")
	mgr, err := NewManager(storageDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(storageDir); err != nil {
		t.Fatal(err)
	}
	const blocker = "storage root blocker"
	if err := os.WriteFile(storageDir, []byte(blocker), 0600); err != nil {
		t.Fatal(err)
	}

	receipt, err := mgr.InstallRuntime(context.Background(), catalogID)
	if err == nil {
		t.Fatal("InstallRuntime succeeded with a regular file as storage root")
	}
	if receipt != nil {
		t.Fatalf("InstallRuntime receipt = %#v, want nil", receipt)
	}
	mgr.CleanIncompleteStages()
	contents, readErr := os.ReadFile(storageDir)
	if readErr != nil {
		t.Fatalf("read storage blocker: %v", readErr)
	}
	if string(contents) != blocker {
		t.Fatalf("storage blocker = %q, want unchanged %q", contents, blocker)
	}
}

func supportedLocalCatalogID(t *testing.T) string {
	t.Helper()
	for _, entry := range StaticCatalog {
		if entry.IsSupportedOnHost() {
			return entry.ID
		}
	}
	t.Skip("no host-supported local catalog entry")
	return ""
}

func TestInstallCancellationPreservesActiveStageAndCleansOnlyItsOwn(t *testing.T) {
	const catalogID = "stage-cancel-current-host"
	started, requestCanceled := make(chan struct{}, 2), make(chan struct{}, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
		requestCanceled <- struct{}{}
	}))
	defer server.Close()

	entry := CatalogEntry{
		ID: catalogID, Product: "node", Version: "20.18.0",
		OS: runtime.GOOS, Arch: runtime.GOARCH, URL: server.URL + "/archive.tar.gz",
		Format: "tar.gz", MaxCompressedBytes: 1024, MaxExtractedBytes: 1024,
		MaxFileCount: 10, ExpectedSHA256: strings.Repeat("0", 64),
		RelativeExecutable: "bin/node", ProbeArgv: []string{"--version"},
		ExpectedVersionPattern: `^v20\.18\.0$`, VerifiedDate: "2026-12-30",
	}
	previous := StaticCatalog
	for _, existing := range previous {
		if existing.ID == catalogID {
			t.Fatalf("catalog ID %q already exists", catalogID)
		}
	}
	StaticCatalog = append(previous, entry)
	defer func() { StaticCatalog = previous }()

	storageDir := t.TempDir()
	mgr, err := NewManager(storageDir)
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetDownloadOptions(DownloadOptions{HTTPClient: server.Client()})
	sentinel := filepath.Join(storageDir, ".stage-manual")
	if err := os.Mkdir(sentinel, 0700); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	var installErr error
	done := make(chan struct{})
	go func() {
		_, installErr = mgr.InstallRuntime(ctx, catalogID)
		close(done)
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}()

	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("download did not start before timeout")
	}

	stages, err := filepath.Glob(filepath.Join(storageDir, ".stage-"+catalogID+"-*"))
	if err != nil {
		t.Fatal(err)
	}
	var activeStage string
	for _, stage := range stages {
		info, err := os.Stat(stage)
		if err == nil && info.IsDir() {
			activeStage = stage
			break
		}
	}
	if activeStage == "" {
		t.Fatal("active download stage not found")
	}
	marker, err := os.ReadFile(filepath.Join(activeStage, ".poorcloud-stage"))
	if err != nil || string(marker) != filepath.Base(activeStage) {
		t.Fatalf("stage marker = %q, read error = %v; want %q", marker, err, filepath.Base(activeStage))
	}
	secondCtx, secondCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer secondCancel()
	secondDone := make(chan error, 1)
	go func() {
		_, err := mgr.InstallRuntime(secondCtx, catalogID)
		secondDone <- err
	}()
	select {
	case err := <-secondDone:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("second InstallRuntime error = %v; want context deadline exceeded", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second InstallRuntime did not return before the held download was released")
	}
	select {
	case <-requestCanceled:
		t.Fatal("second InstallRuntime canceled the original download")
	default:
	}
	if _, err := os.Stat(activeStage); err != nil {
		t.Fatalf("second InstallRuntime removed active download stage: %v", err)
	}

	if _, err := NewManager(storageDir); err != nil {
		t.Fatalf("NewManager while download is active: %v", err)
	}
	mgr.CleanIncompleteStages()
	if _, err := os.Stat(activeStage); err != nil {
		t.Fatalf("cleanup removed active download stage: %v", err)
	}

	cancel()
	select {
	case <-done:
		if !errors.Is(installErr, context.Canceled) {
			t.Fatalf("InstallRuntime error = %v, want context cancellation", installErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("InstallRuntime did not return after cancellation")
	}
	select {
	case <-requestCanceled:
	case <-time.After(5 * time.Second):
		t.Fatal("server request did not observe cancellation")
	}

	freshCtx, freshCancel := context.WithCancel(context.Background())
	freshDone := make(chan error, 1)
	go func() {
		_, err := mgr.InstallRuntime(freshCtx, catalogID)
		freshDone <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		freshCancel()
		t.Fatal("fresh InstallRuntime remained blocked after the original download was canceled")
	}
	freshCancel()
	select {
	case err := <-freshDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("fresh InstallRuntime error = %v, want context cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("fresh InstallRuntime did not return after cancellation")
	}
	select {
	case <-requestCanceled:
	case <-time.After(5 * time.Second):
		t.Fatal("fresh server request did not observe cancellation")
	}

	if _, err := os.Stat(filepath.Join(storageDir, catalogID)); !os.IsNotExist(err) {
		t.Fatalf("canceled runtime was activated; stat error = %v", err)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("unrelated stage sentinel was removed: %v", err)
	}
	stages, err = filepath.Glob(filepath.Join(storageDir, ".stage-"+catalogID+"-*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stage := range stages {
		t.Errorf("orphan stage remains: %s", filepath.Base(stage))
	}
}
