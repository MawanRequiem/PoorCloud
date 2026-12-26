package projects

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"localcloud/engine/core"
)

func TestStrictHostProtectionRejectsOvercommittedSave(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)
	core.SetStorageDir(dir)
	t.Cleanup(core.ResetStorageDir)
	capacity := core.GetSystemInfo()
	if capacity.CPUCores == 0 || capacity.TotalRAMMB < 1024 {
		t.Skip("test requires known host capacity and 1 GiB RAM")
	}
	cfg := &core.AppConfig{HostProtection: &core.HostProtection{Mode: "strict", MemoryHeadroomMB: capacity.TotalRAMMB - 1024}}
	if err := core.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	a := testConfig(3107, 512)
	a.CPUCores = 0.5
	if _, err := RegisterProject(testScan("first"), a); err != nil {
		t.Fatal(err)
	}
	b := a
	b.Port = 3108
	id, err := RegisterProject(testScan("second"), b)
	if err != nil {
		t.Fatal(err)
	}
	before, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	candidate := before.Config
	candidate.Run.MemoryMB++
	if err := UpdateProjectSettings(id, candidate, before.ConfigRevision); err == nil {
		t.Fatal("save exceeded shared host budget by 1 MB")
	}
	after, err := SnapshotProject(id)
	if err != nil || after.ConfigRevision != before.ConfigRevision || after.Config.Run.MemoryMB != 512 {
		t.Fatalf("rejected save changed project: %+v, %v", after, err)
	}
	b.Port++
	if _, err := RegisterProject(testScan("third"), b); err == nil {
		t.Fatal("registration exceeded shared host budget")
	}
}

func TestStrictHostProtectionRejectsStartBeforeProcessReservation(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)
	core.SetStorageDir(dir)
	t.Cleanup(core.ResetStorageDir)
	capacity := core.GetSystemInfo()
	if capacity.TotalRAMMB == 0 {
		t.Skip("test requires known host RAM capacity")
	}
	id, err := RegisterProject(testScan("launch"), testConfig(3109, 512))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &core.AppConfig{HostProtection: &core.HostProtection{Mode: "strict", MemoryHeadroomMB: capacity.TotalRAMMB}}
	if err := core.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	before, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := StartProject(id, nil, nil, nil, nil, nil); err == nil {
		t.Fatal("launch exceeded host budget")
	}
	after, err := SnapshotProject(id)
	if err != nil || after.Revision != before.Revision || after.ProcessStatus != "stopped" {
		t.Fatalf("blocked launch reserved a run: %+v, %v", after, err)
	}
}

func TestHostWarningRequiresManualConsent(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)
	core.SetStorageDir(dir)
	t.Cleanup(core.ResetStorageDir)
	cfg := &core.AppConfig{HostProtection: &core.HostProtection{Mode: "warn", CPUHeadroom: float64(core.GetSystemInfo().CPUCores)}}
	if err := core.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	run := testConfig(3110, 512)
	run.ProjectPath = filepath.Join(dir, "missing-project")
	id, err := RegisterProject(testScan("warning"), run)
	if err != nil {
		t.Fatal(err)
	}
	attempt := func(confirmation ...func(string) bool) error {
		return StartProject(id, nil, nil, nil, nil, nil, confirmation...)
	}
	for _, confirm := range [][]func(string) bool{nil, {func(string) bool { return false }}} {
		if err := attempt(confirm...); err == nil || !strings.Contains(err.Error(), "host allocation warning") {
			t.Fatalf("unconfirmed launch returned %v", err)
		}
	}
	p, err := SnapshotProject(id)
	if err != nil || p.RunID != "" {
		t.Fatalf("unconfirmed launch reserved a run: %+v, %v", p, err)
	}
	if err := attempt(func(string) bool {
		cfg.HostProtection.Mode = "strict"
		if err := core.SaveConfig(cfg); err != nil {
			t.Fatal(err)
		}
		return true
	}); err == nil || strings.Contains(err.Error(), "host allocation warning") {
		t.Fatalf("consent bypassed a policy changed to strict: %v", err)
	}
	cfg.HostProtection.Mode = "warn"
	if err := core.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	prompted := false
	_ = attempt(func(message string) bool {
		prompted = strings.Contains(message, "configured limits")
		return true
	})
	p, err = SnapshotProject(id)
	if err != nil || !prompted || p.RunID == "" {
		t.Fatalf("confirmed launch did not reserve a run: prompted=%t, err=%v", prompted, err)
	}
}

func TestFullSettingsPreservesFrameworkAndRejectsStaleSave(t *testing.T) {
	ResetForTesting(t.TempDir())
	id, err := RegisterProject(testScan("framework"), testConfig(3101, 512))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := SnapshotProject(id)
	cfg := p.Config
	cfg.Run.Framework = ""
	cfg.Run.MemoryMB = 768
	if err := UpdateProjectSettings(id, cfg, p.ConfigRevision); err != nil {
		t.Fatal(err)
	}
	updated, _ := SnapshotProject(id)
	if updated.Config.Run.Framework != "vite" {
		t.Fatal("framework lost")
	}
	if err := UpdateProjectSettings(id, cfg, p.ConfigRevision); err == nil {
		t.Fatal("stale save accepted")
	}
}

func TestRuntimeStatusPreservesConfigRevision(t *testing.T) {
	ResetForTesting(t.TempDir())
	id, _ := RegisterProject(testScan("revision"), testConfig(3102, 512))
	before := ListProjects()[0].ConfigRevision
	UpdateProjectFrontendStatus(id, "syncing")
	if ListProjects()[0].ConfigRevision != before {
		t.Fatal("runtime change invalidates config draft")
	}
}

func TestConfigCommitPreservesConcurrentPublicationAndFrontendStatus(t *testing.T) {
	ResetForTesting(t.TempDir())
	id, err := RegisterProject(testScan("publication"), testConfig(3104, 512))
	if err != nil {
		t.Fatal(err)
	}
	if err := changeProject(id, func(candidate *Project) error {
		candidate.Config.Publishing.TunnelID = "fixture"
		// Connector readiness can arrive while provisioning IDs are being persisted.
		UpdateProjectTunnel(id, "CONNECTED", "https://api.example.com")
		UpdateProjectFrontendStatus(id, "syncing")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Config.Publishing.TunnelID != "fixture" || p.TunnelStatus != "CONNECTED" || p.PublishingStatus != "connected" || p.FrontendStatus != "syncing" {
		t.Fatalf("provisioning commit lost live status: tunnel=%s publishing=%s frontend=%s", p.TunnelStatus, p.PublishingStatus, p.FrontendStatus)
	}
}

func TestFailedCandidateDoesNotChangeMemory(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)
	id, _ := RegisterProject(testScan("failure"), testConfig(3103, 512))
	p, _ := SnapshotProject(id)
	file := filepath.Join(dir, "projects.json")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(file, 0700)
	cfg := p.Config
	cfg.Run.MemoryMB = 768
	if err := UpdateProjectFullConfig(id, cfg); err == nil {
		t.Fatal("expected write failure")
	}
	after, _ := SnapshotProject(id)
	if after.Config.Run.MemoryMB != 512 || after.ConfigRevision != p.ConfigRevision {
		t.Fatal("failed candidate became visible")
	}
}

func TestDeploymentCompletionRejectedAfterUnlink(t *testing.T) {
	ResetForTesting(t.TempDir())
	id, _ := RegisterProject(testScan("deployment"), testConfig(3104, 512))
	cfg := &FrontendConfig{ConnectionID: "conn_test", ProjectID: "prj_test", Target: FrontendTargetPreview, EnvKey: "API_URL", RequestMode: FrontendRequestModeServer}
	if err := SetProjectFrontend(id, cfg); err != nil {
		t.Fatal(err)
	}
	op, err := BeginFrontendDeployment(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := FinishFrontendDeployment(id, op.OperationID, "dpl_1", "fixture.vercel.app", "syncing", ""); err != nil {
		t.Fatal(err)
	}
	recovered, err := BeginFrontendDeployment(id)
	if err != nil || recovered.DeploymentID != "dpl_1" {
		t.Fatal("did not recover existing ID")
	}
	if err := SetProjectFrontend(id, nil); err != nil {
		t.Fatal(err)
	}
	if err := FinishFrontendDeployment(id, op.OperationID, "dpl_1", "", "deployed", ""); err == nil {
		t.Fatal("old completion accepted")
	}
}

func TestDeploymentIDSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)
	id, err := RegisterProject(testScan("resume"), testConfig(3110, 512))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &FrontendConfig{ConnectionID: "conn_test", ProjectID: "prj_test", Target: FrontendTargetPreview, EnvKey: "API_URL", RequestMode: FrontendRequestModeServer}
	if err := SetProjectFrontend(id, cfg); err != nil {
		t.Fatal(err)
	}
	op, err := BeginFrontendDeployment(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := FinishFrontendDeployment(id, op.OperationID, "dpl_existing", "fixture.vercel.app", "unknown", "timeout"); err != nil {
		t.Fatal(err)
	}
	ResetForTesting(dir)
	if err := LoadPersisted(); err != nil {
		t.Fatal(err)
	}
	restored, err := BeginFrontendDeployment(id)
	if err != nil {
		t.Fatal(err)
	}
	if restored.OperationID != op.OperationID || restored.DeploymentID != "dpl_existing" {
		t.Fatal("restart lost deployment identity")
	}
}

func TestCorruptProjectLoadBlocksRegistration(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)
	path := filepath.Join(dir, "projects.json")
	os.WriteFile(path, []byte("broken"), 0600)
	if LoadPersisted() == nil {
		t.Fatal("expected load error")
	}
	if _, err := RegisterProject(testScan("corrupt"), testConfig(3105, 512)); err == nil {
		t.Fatal("registration overwrote corrupt file")
	}
	b, _ := os.ReadFile(path)
	if string(b) != "broken" {
		t.Fatal("corrupt source replaced")
	}
}

func TestClearNamedTunnelResourcesChecksOwnership(t *testing.T) {
	ResetForTesting(t.TempDir())
	id, err := RegisterProject(testScan("cleanup"), testConfig(3111, 512))
	if err != nil {
		t.Fatal(err)
	}
	owned := PublishingConfig{
		Mode:         PublishingModeNamed,
		ConnectionID: "cf-conn",
		AccountID:    "account",
		ZoneID:       "zone",
		Hostname:     "api.example.com",
		TunnelID:     "tunnel-owned",
		DNSRecordID:  "dns-owned",
		OwnedTunnel:  true,
		OwnedDNS:     true,
	}
	if err := changeProject(id, func(p *Project) error {
		p.Config.Publishing = owned
		p.ConfigRevision++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := ClearNamedTunnelResources(id, "tunnel-owned", "dns-owned"); err != nil {
		t.Fatal(err)
	}
	cleared, _ := SnapshotProject(id)
	if cleared.Config.Publishing.TunnelID != "" || cleared.Config.Publishing.DNSRecordID != "" || cleared.Config.Publishing.OwnedTunnel || cleared.Config.Publishing.OwnedDNS {
		t.Fatalf("owned resource metadata was not cleared: %+v", cleared.Config.Publishing)
	}
	if err := ClearNamedTunnelResources(id, "tunnel-owned", ""); err == nil {
		t.Fatal("stale cleanup request was accepted")
	}
}

func TestDisableAutoSyncPreservesUnknownOutcome(t *testing.T) {
	ResetForTesting(t.TempDir())
	id, err := RegisterProject(testScan("pending"), testConfig(3104, 512))
	if err != nil {
		t.Fatal(err)
	}
	f := FrontendConfig{ConnectionID: "conn_test", ProjectID: "prj_test", Target: FrontendTargetProduction, EnvKey: "API_URL", AutoSync: true}
	if err := SetProjectFrontend(id, &f); err != nil {
		t.Fatal(err)
	}
	if _, err := BeginFrontendDeploymentAt(id, 1); err == nil {
		t.Fatal("stale consent accepted")
	}
	op, err := BeginFrontendDeployment(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := FinishFrontendDeployment(id, op.OperationID, "", "", "unknown", ""); err != nil {
		t.Fatal(err)
	}
	f.AutoSync = false
	if err := SetProjectFrontend(id, &f); err != nil {
		t.Fatal(err)
	}
	if _, err := BeginFrontendDeployment(id); err == nil {
		t.Fatal("forgot unknown operation")
	}
}
