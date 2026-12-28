package projects

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"localcloud/engine/scanner"
)

func TestSnapshotManagedServiceResourcesKeepsZeroAndUnknownForCurrentRuns(t *testing.T) {
	ResetForTesting(t.TempDir())
	current := &managedService{config: ServiceConfig{ServiceID: "web"}, runID: "web-run", ctx: context.Background(), status: "running", ramAvailable: true, ramMB: 0, cpuAvailable: false}
	stale := &managedService{config: ServiceConfig{ServiceID: "api"}, runID: "old-api-run", ctx: context.Background(), status: "running", ramAvailable: true, ramMB: 2048, cpuAvailable: true, cpuPercent: 90}
	registry.mu.Lock()
	registry.projects["metrics"] = &Project{ProjectID: "metrics", RunID: "app-run", RamMB: 0, CpuPercent: 0, RamAvailable: true, CpuAvailable: false, serviceRuns: map[string]*managedService{"web": current, "api": stale}}
	registry.mu.Unlock()

	state, ok := SnapshotManagedServiceResources("metrics", "app-run", "web", "web-run")
	if !ok || state.RamMB != 0 || !state.RamAvailable || state.CpuPercent != 0 || state.CpuAvailable {
		t.Fatalf("current service snapshot = %+v, accepted=%v", state, ok)
	}
	if _, ok := SnapshotManagedServiceResources("metrics", "app-run", "api", "new-api-run"); ok {
		t.Fatal("accepted stale service run")
	}
	if _, ok := SnapshotManagedServiceResources("metrics", "old-app-run", "web", "web-run"); ok {
		t.Fatal("accepted stale application run")
	}
}

func TestRecordManagedResourceKeepsUnmeasuredPairValuesUnknown(t *testing.T) {
	ResetForTesting(t.TempDir())
	web := &managedService{config: ServiceConfig{ServiceID: "web"}, runID: "web-run", ctx: context.Background(), status: "running"}
	api := &managedService{config: ServiceConfig{ServiceID: "api"}, runID: "api-run", ctx: context.Background(), status: "running"}
	registry.mu.Lock()
	registry.projects["metrics"] = &Project{ProjectID: "metrics", RunID: "app-run", ProcessStatus: "running", serviceRuns: map[string]*managedService{"web": web, "api": api}}
	registry.mu.Unlock()

	if !recordManagedResource("metrics", "app-run", web, 1536, 0, false) {
		t.Fatal("failed to record web metrics")
	}
	if !recordManagedResource("metrics", "app-run", api, 512, 25, true) {
		t.Fatal("failed to record API metrics")
	}
	state, err := SnapshotProject("metrics")
	if err != nil || !state.RamAvailable || state.RamMB != 2048 || state.CpuAvailable {
		t.Fatalf("did not preserve known RAM and unknown CPU: state=%+v err=%v", state, err)
	}
	if !recordManagedResource("metrics", "app-run", web, 1536, 50, true) {
		t.Fatal("failed to record web CPU metrics")
	}
	state, err = SnapshotProject("metrics")
	if err != nil || !state.RamAvailable || state.RamMB != 2048 || !state.CpuAvailable || state.CpuPercent != 75 {
		t.Fatalf("did not aggregate both services: state=%+v err=%v", state, err)
	}
}

func TestLegacySettingsPreserveSingleServiceAndApplyLimits(t *testing.T) {
	root := t.TempDir()
	ResetForTesting(t.TempDir())
	cfg := ProjectConfig{Run: testConfig(5311, 512), Health: DefaultHealthConfig(), Publishing: DefaultPublishingConfig()}
	cfg.Run.ProjectPath = root
	cfg.Run.Framework = "vite"
	cfg.Services = []ServiceConfig{{ServiceID: "web", Role: ServiceRoleWeb, RootDir: root, Runtime: ServiceRuntimeNode, Port: 5311, MemoryMB: 512, CPUCores: 1, Health: cfg.Health, DevCommand: scannerCommand(scanner.PackageServiceCommand("npm", "vite", "dev")), EnvBindings: map[string]string{"MODE": "local"}}}
	endpoint := DefaultBackendEndpointConfig()
	cfg.BackendEndpoint = &endpoint
	id, err := RegisterProjectWithConfig(&scanner.ScanResult{Name: "settings", ProjectPath: root, Framework: "vite"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)
	p, _ := SnapshotProject(id)
	next := cloneProjectConfig(p.Config)
	next.Services = nil
	next.BackendEndpoint = nil
	next.Run.Port = 5312
	next.Run.MemoryMB = 768
	next.Run.ScriptName = "start"
	next.Health.Path = "/ready"
	if err := UpdateProjectSettings(id, next, p.ConfigRevision); err != nil {
		t.Fatal(err)
	}
	saved, _ := SnapshotProject(id)
	svc := saved.Config.Services[0]
	if svc.Port != 5312 || svc.MemoryMB != 768 || svc.Health.Path != "/ready" || svc.EnvBindings["MODE"] != "local" || saved.Config.BackendEndpoint == nil {
		t.Fatalf("lost or ineffective settings: %+v", saved.Config)
	}
	want := scannerCommand(scanner.PackageServiceCommand("npm", "vite", "start"))
	if !reflect.DeepEqual(svc.DevCommand, want) {
		t.Fatalf("wrong command: %+v", svc.DevCommand)
	}
}

func TestManagedRuntimeSelectionPreservesLegacyEdits(t *testing.T) {
	root := t.TempDir()
	ResetForTesting(t.TempDir())
	cfg := ProjectConfig{Run: testConfig(5311, 512), Health: DefaultHealthConfig(), Publishing: DefaultPublishingConfig()}
	cfg.Run.ProjectPath, cfg.Run.Framework = root, "vite"
	cfg.Services = []ServiceConfig{{ServiceID: "web", Role: ServiceRoleWeb, RootDir: root, Runtime: ServiceRuntimeNode, Port: 5311, MemoryMB: 512, CPUCores: 1, Health: cfg.Health, DevCommand: scannerCommand(scanner.PackageServiceCommand("npm", "vite", "dev"))}}
	id, err := RegisterProjectWithConfig(&scanner.ScanResult{Name: "runtime settings", ProjectPath: root, Framework: "vite"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)
	p, _ := SnapshotProject(id)
	next := cloneProjectConfig(p.Config)
	next.Services[0].RuntimeSelection = &RuntimeSelectionConfig{Source: RuntimeSourceManaged, CatalogID: "node-20.18.0-windows-x64"}
	next.Run.Port, next.Run.MemoryMB, next.Run.ScriptName = 5312, 768, "start"
	if err := UpdateProjectSettings(id, next, p.ConfigRevision); err != nil {
		t.Fatal(err)
	}
	saved, _ := SnapshotProject(id)
	svc := saved.Config.Services[0]
	if svc.Port != 5312 || svc.MemoryMB != 768 || !reflect.DeepEqual(svc.RuntimeSelection, next.Services[0].RuntimeSelection) || !reflect.DeepEqual(svc.DevCommand, scannerCommand(scanner.PackageServiceCommand("npm", "vite", "start"))) {
		t.Fatalf("combined edits lost: %+v", svc)
	}
}

func TestLiveCPUApplyPreservesOwnerAndRollsBackOnSaveFailure(t *testing.T) {
	if runtime.GOOS != "windows" && !(runtime.GOOS == "linux" && os.Getenv("POORCLOUD_TEST_CGROUP") == "1") {
		t.Skip("requires a Windows Job Object or delegated Linux cgroup")
	}
	id, _ := applicationFixture(t, true, nil)
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	p, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	backend := p.serviceRuns["backend"]
	frontend := p.serviceRuns["frontend"]
	if backend == nil || frontend == nil {
		t.Fatal("pair did not start")
	}
	request := LiveLimitRequest{ProjectID: id, ServiceID: "backend", ApplicationRunID: p.RunID, ServiceRunID: backend.runID, ConfigRevision: p.ConfigRevision, CPUCores: 0.5, MemoryMB: backend.config.MemoryMB}
	impact, err := PrepareLiveLimits(request)
	if err != nil || impact.CPU != "live" || impact.Memory != "unchanged" {
		t.Fatalf("unexpected impact: %+v, %v", impact, err)
	}
	if err := ApplyLiveLimits(request); err != nil {
		t.Fatal(err)
	}
	after, err := SnapshotProject(id)
	if err != nil || after.serviceRuns["backend"] != backend || after.serviceRuns["frontend"] != frontend || after.ConfigRevision != p.ConfigRevision+1 || after.ProcessStatus != "running" {
		t.Fatalf("live update changed process identities or failed to save: %v", err)
	}
	for _, service := range after.Config.Services {
		if service.ServiceID == "backend" && service.CPUCores != 0.5 || service.ServiceID == "frontend" && service.CPUCores != frontend.config.CPUCores {
			t.Fatalf("saved unexpected cap for %s: %v", service.ServiceID, service.CPUCores)
		}
	}
	request.ConfigRevision, request.CPUCores = after.ConfigRevision, 0.25
	request.MemoryMB += 64
	registry.mu.Lock()
	registry.loadErr = fmt.Errorf("injected read-only storage")
	registry.mu.Unlock()
	t.Cleanup(func() { registry.mu.Lock(); registry.loadErr = nil; registry.mu.Unlock() })
	if err := ApplyLiveLimits(request); err == nil || !strings.Contains(err.Error(), "injected read-only storage") {
		t.Fatalf("save failure was not returned: %v", err)
	}
	impact, err = PrepareLiveLimits(request)
	if err != nil || impact.CurrentCPUCores != 0.5 || impact.CurrentMemoryMB != request.MemoryMB-64 || impact.CPU != "live" || impact.Memory != "live" {
		t.Fatalf("failed save changed persisted cap or left enforcement uncertain: %+v, %v", impact, err)
	}
}

func TestRestartWithLimitsKeepsSiblingRunning(t *testing.T) {
	if runtime.GOOS != "windows" && !(runtime.GOOS == "linux" && os.Getenv("POORCLOUD_TEST_CGROUP") == "1") {
		t.Skip("requires a Windows Job Object or delegated Linux cgroup")
	}
	id, _ := applicationFixture(t, true, nil)
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	p, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	backend, frontend := p.serviceRuns["backend"], p.serviceRuns["frontend"]
	request := LiveLimitRequest{ProjectID: id, ServiceID: "frontend", ApplicationRunID: p.RunID, ServiceRunID: frontend.runID, ConfigRevision: p.ConfigRevision, CPUCores: frontend.config.CPUCores, MemoryMB: frontend.config.MemoryMB + 64}
	if err := RestartWithLimits(request, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	after, err := SnapshotProject(id)
	if err != nil || after.serviceRuns["backend"] != backend || after.serviceRuns["frontend"] == frontend || after.ProcessStatus != "running" {
		t.Fatalf("wrong restart ownership or state: %v", err)
	}
	if after.serviceRuns["frontend"].config.MemoryMB != request.MemoryMB || after.ConfigRevision != request.ConfigRevision+1 {
		t.Fatal("restart did not apply and persist the requested cap")
	}
	if err := RestartWithLimits(request, ApplicationCallbacks{}); err == nil {
		t.Fatal("restarted a replacement owner with stale approval")
	}
	request.ConfigRevision = after.ConfigRevision
	request.ServiceRunID = after.serviceRuns["frontend"].runID
	request.MemoryMB += 64
	registry.mu.Lock()
	registry.loadErr = fmt.Errorf("injected read-only storage")
	registry.mu.Unlock()
	t.Cleanup(func() { registry.mu.Lock(); registry.loadErr = nil; registry.mu.Unlock() })
	if err := RestartWithLimits(request, ApplicationCallbacks{}); err == nil || !strings.Contains(err.Error(), "injected read-only storage") {
		t.Fatalf("save failure was not returned: %v", err)
	}
	restored, err := SnapshotProject(id)
	if err != nil || restored.serviceRuns["backend"] != backend || restored.ProcessStatus != "running" || restored.ConfigRevision != after.ConfigRevision || restored.serviceRuns["frontend"].config.MemoryMB != request.MemoryMB-64 {
		t.Fatalf("failed save did not restore previous limits and keep sibling running: %v", err)
	}
}

func TestPrepareLiveLimitsRejectsReplacementService(t *testing.T) {
	ResetForTesting(t.TempDir())
	registry.mu.Lock()
	registry.projects["project"] = &Project{ProjectID: "project", RunID: "application", ConfigRevision: 2, serviceRuns: map[string]*managedService{
		"web": {runID: "replacement", status: "running", config: ServiceConfig{ServiceID: "web", CPUCores: 1, MemoryMB: 512}},
	}}
	registry.mu.Unlock()
	request := LiveLimitRequest{ProjectID: "project", ServiceID: "web", ApplicationRunID: "application", ServiceRunID: "previous", ConfigRevision: 2, CPUCores: 0.5, MemoryMB: 512}
	if _, err := PrepareLiveLimits(request); err == nil || !strings.Contains(err.Error(), "service run changed") {
		t.Fatalf("replacement service was not rejected: %v", err)
	}
	request.ServiceRunID, request.ConfigRevision = "replacement", 1
	if _, err := PrepareLiveLimits(request); err == nil || !strings.Contains(err.Error(), "settings changed") {
		t.Fatalf("stale config was not rejected: %v", err)
	}
}

func TestPairedServiceSettingsUpdateOneServiceAndRejectStaleOrCollidingPorts(t *testing.T) {
	id, _ := applicationFixture(t, true, nil)
	before, err := SnapshotProject(id)
	if err != nil { t.Fatal(err) }
	backend, frontend := before.Config.Services[0], before.Config.Services[1]
	updated := cloneProjectConfig(before.Config)
	updated.Services[0].Port = applicationFreePort(t)
	for updated.Services[0].Port == frontend.Port {
		updated.Services[0].Port = applicationFreePort(t)
	}
	updated.Services[0].Health.Path = "/ready"
	if err := UpdateProjectSettings(id, updated, before.ConfigRevision); err != nil { t.Fatal(err) }
	after, err := SnapshotProject(id)
	if err != nil { t.Fatal(err) }
	if after.Config.Services[0].Port == backend.Port || after.Config.Services[0].Health.Path != "/ready" || !reflect.DeepEqual(after.Config.Services[1], frontend) {
		t.Fatalf("single-service edit changed unexpected config: %+v", after.Config.Services)
	}
	if err := UpdateProjectSettings(id, updated, before.ConfigRevision); err == nil || !strings.Contains(err.Error(), "settings changed elsewhere") {
		t.Fatalf("stale revision was not rejected: %v", err)
	}
	collision := cloneProjectConfig(after.Config)
	collision.Services[0].Port = collision.Services[1].Port
	if err := UpdateProjectSettings(id, collision, after.ConfigRevision); err == nil {
		t.Fatal("colliding service ports were accepted")
	}
	unchanged, err := SnapshotProject(id)
	if err != nil { t.Fatal(err) }
	if !reflect.DeepEqual(after.Config, unchanged.Config) || after.ConfigRevision != unchanged.ConfigRevision {
		t.Fatal("rejected settings update mutated project config")
	}
}

func TestPairSettingsCannotEraseTopologyOrEditActivePartialRun(t *testing.T) {
	id, _ := applicationFixture(t, true, nil)
	p, _ := SnapshotProject(id)
	missing := cloneProjectConfig(p.Config)
	missing.Services = nil
	if err := UpdateProjectSettings(id, missing, p.ConfigRevision); err == nil {
		t.Fatal("legacy settings erased service pair")
	}
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	if err := StopService(id, "frontend"); err != nil {
		t.Fatal(err)
	}
	p, _ = SnapshotProject(id)
	next := cloneProjectConfig(p.Config)
	next.Services[0].Port++
	if err := UpdateProjectSettings(id, next, p.ConfigRevision); err == nil {
		t.Fatal("edited active backend in partial application")
	}
	saved, _ := SnapshotProject(id)
	if !reflect.DeepEqual(saved.Config, p.Config) {
		t.Fatal("failed settings update mutated live config")
	}
}
