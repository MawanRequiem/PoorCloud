package projects

import (
	"reflect"
	"strings"
	"testing"

	"localcloud/engine/scanner"
)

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
