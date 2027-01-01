package projects

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"localcloud/engine/runtimes"
)

func createMockRuntimeTarGz(t *testing.T, execRelPath, versionOutput string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	script := "#!/bin/sh\necho '" + versionOutput + "'\n"
	if runtime.GOOS == "windows" {
		script = "@echo " + versionOutput + "\r\n"
	}

	hdr := &tar.Header{
		Name:     "root/" + execRelPath,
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

	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}

	data := buf.Bytes()
	h := sha256.Sum256(data)
	return data, hex.EncodeToString(h[:])
}

func installNativeRuntime(t *testing.T, storage, catalogID string) *runtimes.Manager {
	t.Helper()
	manager, err := runtimes.NewManager(filepath.Join(storage, "runtimes"))
	if err != nil {
		t.Fatal(err)
	}

	entry, err := runtimes.LookupCatalog(catalogID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if receipt, err := manager.InstallRuntime(ctx, catalogID); err == nil || receipt != nil {
		t.Fatalf("canceled install returned receipt %v, error %v", receipt, err)
	}
	if _, err := os.Stat(filepath.Join(storage, "runtimes", catalogID)); !os.IsNotExist(err) {
		t.Fatalf("canceled install activated runtime: %v", err)
	}

	receipt, err := manager.InstallRuntime(t.Context(), catalogID)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.CatalogID != entry.ID || receipt.Product != entry.Product || receipt.Version != entry.Version || receipt.SHA256 != entry.ExpectedSHA256 || receipt.RelativeExecutable != entry.RelativeExecutable || receipt.RelativePackageExec != entry.RelativePackageExec {
		t.Fatalf("installed receipt does not match selected catalog %q: %+v", catalogID, receipt)
	}
	manager, err = runtimes.NewManager(filepath.Join(storage, "runtimes"))
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range manager.ListRuntimeCatalog() {
		if status.CatalogEntry.ID == catalogID {
			if !status.Installed || status.Version != entry.Version {
				t.Fatalf("reopened manager selected unexpected runtime status: %+v", status)
			}
			return manager
		}
	}
	t.Fatalf("reopened manager missing selected catalog %q", catalogID)
	return nil
}

// Explicitly downloads and launches the publisher-verified managed Node entry.
func TestR09ManagedNodeNative(t *testing.T) {
	if os.Getenv("POORCLOUD_TEST_MANAGED_NODE") != "1" {
		t.Skip("set POORCLOUD_TEST_MANAGED_NODE=1 to download the verified Node fixture")
	}
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	for _, version := range []string{"20.18.0", "22.17.1"} {
		t.Run(version, func(t *testing.T) {
			catalogID := "node-" + version + "-" + runtime.GOOS + "-" + arch
			entry, err := runtimes.LookupCatalog(catalogID)
			if err != nil || !entry.IsSupportedOnHost() {
				t.Fatalf("required runtime %s unavailable: %v", catalogID, err)
			}
			storage := r04Reset(t)
			manager := installNativeRuntime(t, storage, catalogID)
			runtimes.SetDefaultManagerForTesting(manager)
			t.Cleanup(func() { runtimes.SetDefaultManagerForTesting(nil) })
			root := t.TempDir()
			writeManifest(t, root, "package.json", `{"name":"managed-fixture","scripts":{"dev":"node server.js"}}`)
			writeManifest(t, root, "server.js", `require('http').createServer((req,res)=>res.end(process.version)).listen(Number(process.env.PORT),'127.0.0.1')`)
			service := r03Service(root, ServiceRuntimeNode, ServiceRoleWeb, r03FreePort(t))
			service.DevCommand = &StructuredCommand{Executable: "npm", Args: []string{"run", "dev"}}
			service.RuntimeSelection = &RuntimeSelectionConfig{Source: RuntimeSourceManaged, CatalogID: catalogID}
			service.Health.StartupSeconds = 5
			id := r04Register(t, ProjectConfig{Run: processRunConfig(root), Services: []ServiceConfig{service}})
			if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
				t.Fatal(err)
			}
			if got := r04Get(t, serviceURL(service), http.StatusOK); got != "v"+entry.Version {
				t.Fatalf("managed Node version = %q", got)
			}
			if err := manager.RemoveManagedRuntime(catalogID); err == nil {
				t.Fatal("removed runtime with active owner")
			}
			if err := StopApplication(id); err != nil {
				t.Fatal(err)
			}
			if err := manager.RemoveManagedRuntime(catalogID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Exercise the selected runtime through the real service owner, not just its version probe.
func TestR09ManagedRuntimeNative(t *testing.T) {
	if os.Getenv("POORCLOUD_TEST_MANAGED_RUNTIMES") != "1" {
		t.Skip("set POORCLOUD_TEST_MANAGED_RUNTIMES=1 to download verified runtime fixtures")
	}
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	for _, fixture := range []struct {
		product               ServiceRuntime
		version, file, source string
		args                  []string
	}{
		{ServiceRuntimeBun, "1.1.29", "server.js", `Bun.serve({hostname:"127.0.0.1",port:Number(process.env.PORT),fetch:()=>new Response(Bun.version)})`, []string{"server.js"}},
		{ServiceRuntimePython, "3.12.7", "server.py", `import http.server, os, platform
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(platform.python_version().encode())
http.server.HTTPServer(('127.0.0.1', int(os.environ['PORT'])), Handler).serve_forever()`, []string{"server.py"}},
		{ServiceRuntimeGo, "1.23.1", "main.go", `package main
import("net"; "net/http"; "os"; "runtime"; "strings")
func main(){http.HandleFunc("/",func(w http.ResponseWriter,r *http.Request){w.Write([]byte(strings.TrimPrefix(runtime.Version(),"go")))});if err:=http.ListenAndServe(net.JoinHostPort("127.0.0.1",os.Getenv("PORT")),nil);err!=nil{panic(err)}}`, []string{"run", "main.go"}},
	} {
		t.Run(string(fixture.product), func(t *testing.T) {
			catalogID := string(fixture.product) + "-" + fixture.version + "-" + runtime.GOOS + "-" + arch
			entry, err := runtimes.LookupCatalog(catalogID)
			if err != nil || !entry.IsSupportedOnHost() {
				t.Fatalf("required runtime %s unavailable: %v", catalogID, err)
			}
			storage := r04Reset(t)
			manager := installNativeRuntime(t, storage, catalogID)
			runtimes.SetDefaultManagerForTesting(manager)
			t.Cleanup(func() { runtimes.SetDefaultManagerForTesting(nil) })
			root := t.TempDir()
			writeManifest(t, root, fixture.file, fixture.source)
			service := r03Service(root, fixture.product, ServiceRoleWeb, r03FreePort(t))
			service.DevCommand = &StructuredCommand{Executable: string(fixture.product), Args: fixture.args}
			service.RuntimeSelection = &RuntimeSelectionConfig{Source: RuntimeSourceManaged, CatalogID: catalogID}
			service.Health.StartupSeconds = 45
			if fixture.product == ServiceRuntimeGo {
				writeManifest(t, root, "go.mod", "module fixture.test/service\n\ngo 1.23\n")
				service.EnvBindings = map[string]string{"GOOS": runtime.GOOS, "GOARCH": runtime.GOARCH, "CGO_ENABLED": "0", "GOCACHE": filepath.Join(storage, "go-cache")}
			}
			id := r04Register(t, ProjectConfig{Run: processRunConfig(root), Services: []ServiceConfig{service}})
			if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
				t.Fatal(err)
			}
			if got := r04Get(t, serviceURL(service), http.StatusOK); got != fixture.version {
				t.Fatalf("runtime version = %q, want %q", got, fixture.version)
			}
			if err := manager.RemoveManagedRuntime(catalogID); err == nil {
				t.Fatal("removed runtime with active owner")
			}
			if err := StopApplication(id); err != nil {
				t.Fatal(err)
			}
			if err := manager.RemoveManagedRuntime(catalogID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestR09ManagedRuntimeResolutionAndLease(t *testing.T) {
	tempStorage := t.TempDir()
	mgr, err := runtimes.NewManager(filepath.Join(tempStorage, "runtimes"))
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	runtimes.SetDefaultManagerForTesting(mgr)
	t.Cleanup(func() { runtimes.SetDefaultManagerForTesting(nil) })

	execName := "bin/node"
	if runtime.GOOS == "windows" {
		execName = "node.cmd"
	}

	tarBytes, digest := createMockRuntimeTarGz(t, execName, "v20.18.0")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarBytes)
	}))
	defer server.Close()

	parsed, _ := url.Parse(server.URL)
	catalogID := fmt.Sprintf("test-node-20.18.0-%s-%s", runtime.GOOS, runtime.GOARCH)

	mockCatalog := runtimes.CatalogEntry{
		ID:                     catalogID,
		Product:                "node",
		Version:                "20.18.0",
		OS:                     runtime.GOOS,
		Arch:                   runtime.GOARCH,
		URL:                    server.URL + "/node.tar.gz",
		PermittedRedirectHosts: []string{parsed.Host},
		Format:                 "tar.gz",
		StripComponents:        1,
		MaxCompressedBytes:     10 * 1024 * 1024,
		MaxExtractedBytes:      10 * 1024 * 1024,
		MaxFileCount:           50,
		ExpectedSHA256:         digest,
		RelativeExecutable:     execName,
		RelativePackageExec:    execName,
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `^v?20\.18\.0`,
		VerifiedDate:           "2026-09-13",
	}
	previous := runtimes.StaticCatalog
	runtimes.StaticCatalog = append(runtimes.StaticCatalog, mockCatalog)
	t.Cleanup(func() { runtimes.StaticCatalog = previous })
	mgr.SetDownloadOptions(runtimes.DownloadOptions{HTTPClient: server.Client()})

	serviceConfig := ServiceConfig{
		ServiceID:   "frontend-srv",
		Role:        ServiceRoleFrontend,
		RootDir:     t.TempDir(),
		RuntimeKind: RuntimeKindNative,
		Runtime:     ServiceRuntimeNode,
		Port:        3000,
		RuntimeSelection: &RuntimeSelectionConfig{
			Source:    RuntimeSourceManaged,
			CatalogID: catalogID,
		},
	}

	// 1. Missing managed runtime must return runtime_missing without silently falling back to system
	_, err = ResolveServiceRuntime(context.Background(), serviceConfig)
	if err == nil || !strings.Contains(err.Error(), "runtime_missing") {
		t.Fatalf("expected runtime_missing error, got: %v", err)
	}

	// 2. Install the managed runtime
	receipt, err := mgr.InstallRuntime(context.Background(), catalogID)
	if err != nil {
		t.Fatalf("InstallRuntime failed: %v", err)
	}
	if receipt.CatalogID != catalogID {
		t.Fatalf("unexpected receipt catalogID: %s", receipt.CatalogID)
	}

	wrong := serviceConfig
	wrong.Runtime = ServiceRuntimeBun
	if wrongResolution, err := ResolveServiceRuntime(t.Context(), wrong); err == nil {
		wrongResolution.Lease.Release()
		t.Fatal("Node installation accepted for a Bun service")
	}

	// 3. Resolve again: must acquire lease and resolve managed executable
	resolution, err := ResolveServiceRuntime(context.Background(), serviceConfig)
	if err != nil {
		t.Fatalf("ResolveServiceRuntime failed after install: %v", err)
	}
	if resolution.Source != RuntimeSourceManaged {
		t.Fatalf("expected RuntimeSourceManaged, got %v", resolution.Source)
	}
	if resolution.CatalogID != catalogID {
		t.Fatalf("expected catalogID %s, got %s", catalogID, resolution.CatalogID)
	}
	if !strings.Contains(resolution.Executable, catalogID) {
		t.Fatalf("expected executable path containing catalogID, got: %s", resolution.Executable)
	}
	if resolution.Lease == nil {
		t.Fatal("expected active runtime lease on resolution")
	}

	// 4. Runtime cannot be removed while lease is held
	if err := mgr.RemoveManagedRuntime(catalogID); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("expected in-use removal rejection, got: %v", err)
	}

	// 5. Release lease and verify removal succeeds
	resolution.Lease.Release()
	if err := mgr.RemoveManagedRuntime(catalogID); err != nil {
		t.Fatalf("RemoveManagedRuntime failed after lease release: %v", err)
	}
}
