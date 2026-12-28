package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"localcloud/engine/core"
	"localcloud/engine/operations"
	"localcloud/engine/process"
	"localcloud/engine/projects"
	"localcloud/engine/scanner"
)

func TestResourceUsagePayloadPreservesMeasuredZeroAndAvailability(t *testing.T) {
	payload := resourceUsagePayload("project", "run", "service-run", 0, 0, 42, false)
	if payload["runID"] != "run" || payload["serviceRunID"] != "service-run" || payload["ramMB"] != int64(0) || payload["ramAvailable"] != true || payload["cpuPercent"] != float64(0) || payload["cpuAvailable"] != false || payload["timestamp"] != int64(42) {
		t.Fatalf("resource payload = %#v", payload)
	}
}

func TestResourceUsageSnapshotRejectsReplacementRun(t *testing.T) {
	p := &projects.Project{RunID: "replacement", RamMB: 900, CpuPercent: 80, RamAvailable: true, CpuAvailable: true}
	if _, ok := resourceUsageSnapshot(p, "captured", "service-run"); ok {
		t.Fatal("accepted metrics from a replacement run")
	}
	payload, ok := resourceUsageSnapshot(p, "replacement", "service-run")
	if !ok || payload["runID"] != "replacement" || payload["serviceRunID"] != "service-run" {
		t.Fatalf("snapshot payload = %#v, accepted=%v", payload, ok)
	}
}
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

func TestComposeImportRequiresPickedFile(t *testing.T) {
	app := NewApp()
	if _, err := app.ReviewComposeImport(filepath.Join(t.TempDir(), "compose.yaml"), nil); err == nil || !strings.Contains(err.Error(), "select the Compose file") {
		t.Fatalf("unapproved Compose path: %v", err)
	}
}

func TestComposeImportRejectsChangedReview(t *testing.T) {
	image := os.Getenv("POORCLOUD_TEST_DOCKER")
	if image == "" {
		t.Skip("set POORCLOUD_TEST_DOCKER to a local Node image without declared volumes")
	}
	storage := t.TempDir()
	core.SetStorageDir(storage)
	t.Cleanup(core.ResetStorageDir)
	projects.ResetForTesting(storage)
	root := t.TempDir()
	path := filepath.Join(root, "compose.yaml")
	write := func(arg string) {
		t.Helper()
		data := fmt.Sprintf("services:\n  web:\n    image: %q\n    entrypoint: ['node']\n    command: ['-e', %q]\n", image, arg)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("console.log('one')")
	app := &App{importCompose: path}
	services := []projects.ServiceConfig{{
		ServiceID: "web", Role: projects.ServiceRoleWeb, RuntimeKind: projects.RuntimeKindDocker, Runtime: projects.ServiceRuntimeCustom,
		Port: 3810, MemoryMB: 128, CPUCores: 0.5,
		Docker: &projects.DockerServiceConfig{SelectedService: "web", DeclaredContainerPort: 8080},
	}}
	review, err := app.ReviewComposeImport(path, services)
	if err != nil {
		t.Fatal(err)
	}
	services[0].Docker.ReviewFingerprint = review[0].Fingerprint
	write("console.log('two')")
	if _, err := app.SaveComposeImport(path, services); err == nil || !strings.Contains(err.Error(), "changed since review") {
		t.Fatalf("changed Compose command accepted: %v", err)
	}
	write("console.log('one')")
	id, err := app.SaveComposeImport(path, services)
	if err != nil {
		t.Fatal(err)
	}
	state, err := projects.SnapshotProject(id)
	if err != nil || state.RunID != "" || state.Config.Services[0].Docker.ReviewFingerprint != review[0].Fingerprint {
		t.Fatalf("save did not retain reviewed stopped config: %+v, %v", state, err)
	}
	write("console.log('three')")
	if err := projects.StartApplication(id, projects.ApplicationCallbacks{}); err == nil || !strings.Contains(err.Error(), "changed since review") {
		t.Fatalf("start accepted a changed Compose command: %v", err)
	}
	if _, err := app.SaveComposeImport(path, services); err == nil || !strings.Contains(err.Error(), "select the Compose file") {
		t.Fatalf("picker approval reused: %v", err)
	}
	if err := projects.StopApplication(id); err != nil {
		t.Fatal(err)
	}
	refreshed, err := app.ReviewProjectDocker(id, state.ConfigRevision)
	if err != nil || refreshed[0].Fingerprint == review[0].Fingerprint {
		t.Fatalf("did not review the changed command: %v", err)
	}
	if err := app.SaveProjectDockerReview(id, state.ConfigRevision, refreshed); err != nil {
		t.Fatal(err)
	}
	state, err = projects.SnapshotProject(id)
	if err != nil || state.Config.Services[0].Docker.ReviewFingerprint != refreshed[0].Fingerprint {
		t.Fatalf("did not save the new reviewed identity: %v", err)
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
