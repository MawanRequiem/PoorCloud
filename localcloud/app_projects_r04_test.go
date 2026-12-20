package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"localcloud/engine/core"
	"localcloud/engine/operations"
	"localcloud/engine/process"
	"localcloud/engine/projects"
	"localcloud/engine/scanner"
)

func TestR04WailsBuildPreviewAdapterHelper(t *testing.T) {
	if os.Getenv("POORCLOUD_R04_WAILS_BUILD") != "1" {
		return
	}
	if err := os.MkdirAll("dist", 0755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(4)
	}
	if err := os.WriteFile(filepath.Join("dist", "index.html"), []byte("wails-static"), 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(5)
	}
}

func TestSaveApplicationNeverExecutesOrGrantsOutsideRoots(t *testing.T) {
	storage := t.TempDir()
	core.SetStorageDir(storage)
	t.Cleanup(core.ResetStorageDir)
	projects.ResetForTesting(storage)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"fixture","scripts":{"dev":"node index.js"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	app := NewApp()
	id, err := app.SaveApplication(root, projects.ProjectConfig{})
	if err != nil {
		t.Fatal(err)
	}
	state, err := projects.SnapshotProject(id)
	if err != nil || state.RunID != "" || state.ProcessStatus != "stopped" || len(state.Config.Services) != 1 {
		t.Fatalf("save started or lost service: %+v, %v", state, err)
	}
	outside := t.TempDir()
	cfg := state.Config
	cfg.Services[0].RootDir = outside
	cfg.AuthorizedRoots = []string{outside}
	if _, err := app.SaveApplication(root, cfg); err == nil {
		t.Fatal("forged root authorization accepted")
	}
}

func TestSaveApplicationConsumesSeparatelyApprovedRoot(t *testing.T) {
	storage := t.TempDir()
	core.SetStorageDir(storage)
	t.Cleanup(core.ResetStorageDir)
	projects.ResetForTesting(storage)
	root, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{root, second} {
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"fixture","scripts":{"dev":"node index.js"}}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	primary, err := scanner.ScanApplication(root)
	if err != nil {
		t.Fatal(err)
	}
	extra, err := scanner.ScanApplication(second)
	if err != nil {
		t.Fatal(err)
	}
	app := &App{importRoot: extra.Services[0].RootDir}
	primary.Services[0].Role, primary.Services[0].ServiceID = "frontend", "frontend"
	extra.Services[0].Role, extra.Services[0].ServiceID, extra.Services[0].Port = "backend", "backend", 4080
	primary.Services = append(primary.Services, extra.Services[0])
	cfg, err := projects.PrepareApplicationConfig(primary, projects.ProjectConfig{AuthorizedRoots: []string{app.importRoot}})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Services[0].BindAddress = "0.0.0.0"
	cfg.Services[0].PublicBindConfirmed = true
	id, err := app.SaveApplication(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	state, err := projects.SnapshotProject(id)
	if err != nil || len(state.Config.Services) != 2 || state.RunID != "" {
		t.Fatalf("pair import failed: %+v, %v", state, err)
	}
	if service := state.Config.Services[0]; service.BindAddress != "127.0.0.1" || service.PublicBindConfirmed {
		t.Fatalf("import enabled a public bind: %+v", service)
	}
	if _, err := app.SaveApplication(root, cfg); err == nil {
		t.Fatal("secondary approval was reused")
	}
}

func TestR04WailsBuildPreviewAdapterGate(t *testing.T) {
	storage := t.TempDir()
	core.SetStorageDir(storage)
	t.Cleanup(core.ResetStorageDir)
	projects.ResetForTesting(storage)
	root := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := projects.ProjectConfig{
		Run:    process.RunConfig{ProjectPath: root, MemoryMB: 512, CPUCores: 1},
		Health: projects.DefaultHealthConfig(), Publishing: projects.DefaultPublishingConfig(),
		Services: []projects.ServiceConfig{{
			ServiceID: "static", Role: projects.ServiceRoleWeb, RootDir: root,
			RuntimeKind: projects.RuntimeKindNative, Runtime: projects.ServiceRuntimeCustom,
			BuildCommand: &projects.StructuredCommand{Executable: executable, Args: []string{"-test.run=^TestR04WailsBuildPreviewAdapterHelper$"}},
			PreviewKind:  projects.PreviewKindStatic, OutputDir: "dist", Port: freePortForR04(t),
			BindAddress: "127.0.0.1", Health: projects.DefaultHealthConfig(), MemoryMB: 512, CPUCores: 1,
			EnvBindings: map[string]string{"POORCLOUD_R04_WAILS_BUILD": "1"},
		}},
	}
	projectID, err := projects.RegisterApplicationWithConfig(&scanner.ApplicationScanResult{Name: "r04-wails", RootDir: root}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = projects.RemoveProject(projectID) })

	app := NewApp()
	if _, err := app.PublishApplicationOperation(projectID, 2); err == nil {
		t.Fatal("publication adapter accepted stale revision")
	}
	if _, err := app.PublishApplicationOperation(projectID, 1); err == nil {
		t.Fatal("publication adapter ignored disabled publishing")
	}
	operationResult, err := app.BuildService(projectID, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	operation := *operationResult
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		current, getErr := projects.GetProjectOperation(operation.ID)
		if getErr == nil && current.Status != string(operations.StatusRunning) {
			operation = current
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if operation.Status != string(operations.StatusSucceeded) || operation.ArtifactID == "" {
		t.Fatalf("Wails build operation = %+v", operation)
	}
	preview, err := app.StartPreview(projectID, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Get(preview.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 4096))
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || string(body) != "wails-static" {
		t.Fatalf("Wails preview response = %d %q", response.StatusCode, body)
	}
	if preview.RuntimeMode != "static" || preview.Artifact == nil || preview.Artifact.ArtifactID != operation.ArtifactID {
		t.Fatalf("Wails preview state = %+v", preview)
	}
	if err := app.StopPreview(projectID, "static"); err != nil {
		t.Fatal(err)
	}
}

func freePortForR04(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}
