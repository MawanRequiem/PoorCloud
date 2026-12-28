package projects

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"localcloud/engine/core"
	"localcloud/engine/keyring"
	"localcloud/engine/process"
	"localcloud/engine/scanner"
)

func TestAdaptResourceCallback(t *testing.T) {
	if got := adaptResourceCallback(nil); got != nil {
		t.Fatal("nil listener must remain nil")
	}

	called := false
	adapted := adaptResourceCallback(func(projectID string, ramMB int64, cpuPercent float64, timestamp int64) {
		called = true
		if projectID != "project" || ramMB != 123 || cpuPercent != 4.5 || timestamp != 67 {
			t.Fatalf("unexpected resource callback: %q %d %g %d", projectID, ramMB, cpuPercent, timestamp)
		}
	})
	adapted("project", "run", 123, 4.5, 67, true)
	if !called {
		t.Fatal("resource listener was not dispatched")
	}
}

func testScan(name string) *scanner.ScanResult {
	return &scanner.ScanResult{
		Name:        name,
		Framework:   "vite",
		ProjectPath: "/tmp/" + name,
	}
}

func testConfig(port int, memMB int64) process.RunConfig {
	return process.RunConfig{
		ProjectPath: "/tmp/p",
		Runtime:     "node",
		ScriptName:  "dev",
		Port:        port,
		MemoryMB:    memMB,
		CPUCores:    1,
	}
}

func TestRunIdentityGuardsZeroStatsFromReplacedMonitor(t *testing.T) {
	ResetForTesting(t.TempDir())
	id, err := RegisterProject(testScan("monitor-run-identity"), testConfig(3100, 256))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)

	registry.mu.Lock()
	registry.projects[id].RunID = "run-current"
	registry.projects[id].RamMB = 15
	registry.projects[id].CpuPercent = 6
	registry.mu.Unlock()

	if !IsProjectRunCurrent(id, "run-current") {
		t.Fatal("active run rejected")
	}
	var emitted []struct {
		projectID, runID string
		ramMB            int64
		cpu              float64
		timestamp        int64
		available        bool
	}
	emit := func(projectID, runID string, ramMB int64, cpu float64, timestamp int64, available bool) {
		emitted = append(emitted, struct {
			projectID, runID string
			ramMB            int64
			cpu              float64
			timestamp        int64
			available        bool
		}{projectID, runID, ramMB, cpu, timestamp, available})
	}
	handleResourceMonitorEvent(id, "run-current", context.Background(), map[string]interface{}{
		"ramMB": int64(0), "cpuPercent": float64(0), "timestamp": int64(1234), "cpuAvailable": true,
	}, emit)
	p, _ := SnapshotProject(id)
	if p.RamMB != 0 || !p.RamAvailable || p.CpuPercent != 0 || !p.CpuAvailable {
		t.Fatalf("measured zero sample not retained: %+v", p)
	}
	if len(emitted) != 1 || emitted[0].projectID != id || emitted[0].runID != "run-current" || emitted[0].ramMB != 0 || emitted[0].cpu != 0 || emitted[0].timestamp != 1234 || !emitted[0].available {
		t.Fatalf("resource callback identity/sample mismatch: %+v", emitted)
	}

	handleResourceMonitorEvent(id, "run-current", context.Background(), map[string]interface{}{
		"ramMB": int64(23), "cpuPercent": float64(0), "timestamp": int64(2345), "cpuAvailable": false,
	}, emit)
	p, _ = SnapshotProject(id)
	if p.RamMB != 23 || !p.RamAvailable || p.CpuPercent != 0 || p.CpuAvailable || len(emitted) != 2 || emitted[1].timestamp != 2345 || emitted[1].available {
		t.Fatalf("unavailable CPU sample mismatch: project=%+v emitted=%+v", p, emitted)
	}

	before := len(emitted)
	handleResourceMonitorEvent(id, "run-current", context.Background(), map[string]interface{}{
		"ramMB": "bad", "cpuPercent": float64(9), "timestamp": int64(3456),
	}, emit)
	p, _ = SnapshotProject(id)
	if len(emitted) != before || p.RamMB != 23 || p.CpuPercent != 0 {
		t.Fatalf("malformed sample was accepted: project=%+v emitted=%+v", p, emitted)
	}

	registry.mu.Lock()
	registry.projects[id].RunID = "run-replacement"
	registry.mu.Unlock()
	if IsProjectRunCurrent(id, "run-current") {
		t.Fatal("replaced run accepted")
	}
	if !IsProjectRunCurrent(id, "run-replacement") {
		t.Fatal("replacement run rejected")
	}
	stale := func(runID string, ctx context.Context) {
		t.Helper()
		handleResourceMonitorEvent(id, runID, ctx, map[string]interface{}{
			"ramMB": int64(99), "cpuPercent": float64(99), "timestamp": int64(4567), "cpuAvailable": true,
		}, emit)
	}
	stale("run-current", context.Background())
	stale("run-replacement", canceledContext(t))
	p, _ = SnapshotProject(id)
	if len(emitted) != before || p.RamMB != 23 || p.CpuPercent != 0 || p.CpuAvailable {
		t.Fatalf("inactive monitor changed state or emitted: project=%+v emitted=%+v", p, emitted)
	}
}

func TestIsProjectRunCurrentRejectsReplacedRun(t *testing.T) {
	ResetForTesting(t.TempDir())
	id, err := RegisterProject(testScan("monitor-current"), testConfig(3100, 256))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)
	registry.mu.Lock()
	registry.projects[id].RunID = "run-new"
	registry.mu.Unlock()
	if IsProjectRunCurrent(id, "run-old") {
		t.Fatal("replaced run accepted")
	}
	if !IsProjectRunCurrent(id, "run-new") {
		t.Fatal("current run rejected")
	}
}

func TestUpdateProjectStatsForRunGuardsSamples(t *testing.T) {
	ResetForTesting(t.TempDir())
	id, err := RegisterProject(testScan("monitor-stats"), testConfig(3100, 256))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)
	registry.mu.Lock()
	registry.projects[id].RunID = "run-current"
	registry.projects[id].RamMB = 12
	registry.projects[id].CpuPercent = 8
	registry.projects[id].RamAvailable = true
	registry.projects[id].CpuAvailable = true
	registry.mu.Unlock()

	t.Run("genuine zero", func(t *testing.T) {
		if !updateProjectStatsForRun(id, "run-current", context.Background(), 0, 0, true) {
			t.Fatal("current sample rejected")
		}
		p, _ := SnapshotProject(id)
		if p.RamMB != 0 || !p.RamAvailable || p.CpuPercent != 0 || !p.CpuAvailable {
			t.Fatalf("zero sample not retained: %+v", p)
		}
	})
	t.Run("CPU unavailable", func(t *testing.T) {
		if !updateProjectStatsForRun(id, "run-current", context.Background(), 23, 0, false) {
			t.Fatal("first CPU sample rejected")
		}
		p, _ := SnapshotProject(id)
		if p.RamMB != 23 || !p.RamAvailable || p.CpuPercent != 0 || p.CpuAvailable {
			t.Fatalf("CPU availability lost: %+v", p)
		}
	})
	for _, tc := range []struct {
		name  string
		runID string
		ctx   context.Context
	}{
		{name: "stale run", runID: "run-old", ctx: context.Background()},
		{name: "canceled context", runID: "run-current", ctx: canceledContext(t)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if updateProjectStatsForRun(id, tc.runID, tc.ctx, 99, 99, true) {
				t.Fatal("inactive sample accepted")
			}
			p, _ := SnapshotProject(id)
			if p.RamMB != 23 || p.CpuPercent != 0 || p.CpuAvailable {
				t.Fatalf("inactive sample changed stats: %+v", p)
			}
		})
	}
}

func canceledContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// Regression: when a dev server exited, nothing updated the registry, so the
// project stayed "running" forever and the frontend never learned of the exit.
func TestApplyProcessExitTransitionsStatus(t *testing.T) {
	ResetForTesting(t.TempDir())

	id, err := RegisterProject(testScan("exit-clean"), testConfig(3101, 256))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)

	SetProjectRunning(id, nil)

	applyProcessExit(id, 0)
	p, err := GetProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != StatusStopped {
		t.Fatalf("clean exit: status = %q, want %q", p.Status, StatusStopped)
	}

	SetProjectRunning(id, nil)
	applyProcessExit(id, 1)
	if p.Status != StatusError {
		t.Fatalf("crash exit: status = %q, want %q", p.Status, StatusError)
	}
	if p.Running != nil {
		t.Fatal("dead process must be cleared from Running")
	}
}

// Regression: the frontend chart limit was bound to live RAM usage
// (ProjectState.RamMB) instead of the configured memory limit.
func TestListProjectsIncludesMemoryLimit(t *testing.T) {
	ResetForTesting(t.TempDir())

	id, err := RegisterProject(testScan("limit"), testConfig(3102, 512))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)

	for _, state := range ListProjects() {
		if state.ProjectID == id {
			if state.MemoryLimitMB != 512 {
				t.Fatalf("MemoryLimitMB = %d, want 512", state.MemoryLimitMB)
			}
			return
		}
	}
	t.Fatal("registered project missing from ListProjects")
}

// KB gap: concurrency test for ProjectRegistry (run with -race).
func TestRegistryConcurrentAccess(t *testing.T) {
	ResetForTesting(t.TempDir())

	ids := make(chan string, 32)
	var prodWG sync.WaitGroup
	for i := 0; i < 8; i++ {
		prodWG.Add(1)
		go func(i int) {
			defer prodWG.Done()
			id, err := RegisterProject(testScan(fmt.Sprintf("c%d", i)), testConfig(3200+i, 256))
			if err != nil {
				t.Error(err)
				return
			}
			ids <- id
		}(i)
	}
	go func() {
		prodWG.Wait()
		close(ids)
	}()

	stop := make(chan struct{})
	var listWG sync.WaitGroup
	for i := 0; i < 4; i++ {
		listWG.Add(1)
		go func() {
			defer listWG.Done()
			for {
				select {
				case <-stop:
					return
				default:
					ListProjects()
				}
			}
		}()
	}

	var consWG sync.WaitGroup
	consWG.Add(1)
	go func() {
		defer consWG.Done()
		for id := range ids {
			SetProjectRunning(id, nil)
			UpdateProjectStats(id, 100, 12.5)
			UpdateProjectTunnel(id, "CONNECTED", "https://x.trycloudflare.com")
			applyProcessExit(id, 0)
			GetProject(id)
		}
	}()

	prodWG.Wait()
	consWG.Wait()
	close(stop)
	listWG.Wait()
}

// Editing is only allowed while the project is stopped; otherwise the
// running process and its limits would silently disagree with the UI.
func TestUpdateProjectConfig(t *testing.T) {
	ResetForTesting(t.TempDir())

	id, err := RegisterProject(testScan("edit"), testConfig(3301, 256))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)

	if err := UpdateProjectConfig(id, testConfig(3302, 1024)); err != nil {
		t.Fatal(err)
	}
	for _, s := range ListProjects() {
		if s.ProjectID == id {
			if s.Port != 3302 || s.MemoryLimitMB != 1024 {
				t.Fatalf("after edit: port=%d mem=%d, want 3302/1024", s.Port, s.MemoryLimitMB)
			}
		}
	}

	SetProjectRunning(id, nil)
	if err := UpdateProjectConfig(id, testConfig(3303, 512)); err == nil {
		t.Fatal("editing a running project must be rejected")
	}
}

func TestRemoveProjectRejectsUnknownID(t *testing.T) {
	setupRemovalTest(t)
	if err := RemoveProject("not-a-project"); err == nil {
		t.Fatal("expected unknown project rejection")
	}
}

func setupRemovalTest(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	ResetForTesting(dir)
	core.SetStorageDir(dir)
	t.Cleanup(core.ResetStorageDir)
	return dir
}

func TestRemoveProjectRejectsValidUnknownID(t *testing.T) {
	setupRemovalTest(t)
	if err := RemoveProject("9f893d92-5f69-4f74-8834-f8ae154bd940"); err == nil {
		t.Fatal("expected unknown project rejection")
	}
}

func TestRemoveProjectPendingJournalFlushFailure(t *testing.T) {
	setupRemovalTest(t)
	id, err := RegisterProject(testScan("pending-journal-failure"), testConfig(3406, 512))
	if err != nil {
		t.Fatal(err)
	}
	journal, err := pendingRemovalPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(journal, 0700); err != nil {
		t.Fatal(err)
	}

	if err := RemoveProject(id); err == nil {
		t.Fatal("removal ignored pending journal flush failure")
	}
	if _, err := SnapshotProject(id); err != nil {
		t.Fatalf("project unregistered before journal flush: %v", err)
	}
}

func TestRetryPendingRemovalMalformedRecord(t *testing.T) {
	setupRemovalTest(t)
	journal, err := pendingRemovalPath()
	if err != nil {
		t.Fatal(err)
	}
	malformed := []byte(`[{"projectID":"not-a-uuid","artifacts":[]}]`)
	if err := os.WriteFile(journal, malformed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := retryPendingProjectRemovals(); err == nil {
		t.Fatal("accepted malformed pending removal record")
	}
	got, err := os.ReadFile(journal)
	if err != nil || string(got) != string(malformed) {
		t.Fatalf("malformed journal changed: data=%q error=%v", got, err)
	}
}

func TestRetryPendingRemovalCleanupFailurePreservesJournalAndProjectChecksum(t *testing.T) {
	dir := setupRemovalTest(t)
	id, err := RegisterProject(testScan("checksum-safe-retry"), testConfig(3407, 512))
	if err != nil {
		t.Fatal(err)
	}
	serviceID := "backend"
	artifactDir, err := buildArtifactDirectory(id, serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(artifactDir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(artifactDir, []byte("blocks owned cache directory"), 0600); err != nil {
		t.Fatal(err)
	}
	journal, err := pendingRemovalPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := writePendingRemovals([]pendingProjectRemoval{{ProjectID: id, Artifacts: []pendingRemovalArtifact{{ServiceID: serviceID, Kind: pendingArtifactStatic}}}}); err != nil {
		t.Fatal(err)
	}
	if err := UnregisterProject(id); err != nil {
		t.Fatal(err)
	}
	projectsPath := filepath.Join(dir, "projects.json")
	projectsBefore, err := os.ReadFile(projectsPath)
	if err != nil {
		t.Fatal(err)
	}
	journalBefore, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	if err := retryPendingProjectRemovals(); err == nil {
		t.Fatal("cleanup succeeded despite blocked owned cache directory")
	}
	projectsAfter, err := os.ReadFile(projectsPath)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(projectsBefore) != sha256.Sum256(projectsAfter) {
		t.Fatal("failed cleanup changed projects.json checksum")
	}
	journalAfter, err := os.ReadFile(journal)
	if err != nil || string(journalAfter) != string(journalBefore) {
		t.Fatalf("failed cleanup changed retry journal: data=%q error=%v", journalAfter, err)
	}
	if err := os.Remove(artifactDir); err != nil {
		t.Fatal(err)
	}
	if err := RemoveProject(id); err != nil {
		t.Fatalf("user-initiated retry after removing cleanup blocker: %v", err)
	}
	if _, err := os.Stat(artifactDir); !os.IsNotExist(err) {
		t.Fatalf("owned cache remains after user-initiated retry: %v", err)
	}
	if pending, err := pendingProjectRemovals(); err != nil || len(pending) != 0 {
		t.Fatalf("pending removals after user-initiated retry = %v, error = %v", pending, err)
	}
}

func TestPendingRemovalPreservesPersistedProjectAfterRestart(t *testing.T) {
	dir := setupRemovalTest(t)
	id, err := RegisterProject(testScan("retained-cleanup-intent"), testConfig(3408, 512))
	if err != nil {
		t.Fatal(err)
	}
	item, consumer := setupRemovalVaultConsumer(t, id, "retained-secret")
	if err := core.SaveConfig(&core.AppConfig{Recovery: &core.RecoveryConfig{Projects: []core.RecoveryProject{{ProjectID: id, Priority: "high"}}}}); err != nil {
		t.Fatal(err)
	}
	serviceID := "backend"
	artifactDir, err := goBuildDirectory(id, serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(artifactDir, 0700); err != nil {
		t.Fatal(err)
	}
	owned := filepath.Join(artifactDir, "binary")
	if err := os.WriteFile(owned, []byte("owned build"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writePendingRemovals([]pendingProjectRemoval{{ProjectID: id, Artifacts: []pendingRemovalArtifact{{ServiceID: serviceID, Kind: pendingArtifactGoBuild}}}}); err != nil {
		t.Fatal(err)
	}

	ResetForTesting(dir)
	if err := LoadPersisted(); err != nil {
		t.Fatal(err)
	}
	if _, err := SnapshotProject(id); err != nil {
		t.Fatalf("persisted project was lost during cleanup recovery: %v", err)
	}
	if _, err := os.Stat(owned); err != nil {
		t.Fatalf("owned Go cache was removed for a persisted project: %v", err)
	}
	config, err := core.LoadConfig()
	if err != nil || len(config.Recovery.Projects) != 1 || config.Recovery.Projects[0].ProjectID != id {
		t.Fatalf("recovery membership = %+v, error = %v", config.Recovery, err)
	}
	if _, err := resolveVaultSecret(item.ID, id, consumer.ServiceID, consumer.EnvKey); err != nil {
		t.Fatalf("vault consumer was removed for a persisted project: %v", err)
	}
	if pending, err := pendingProjectRemovals(); err != nil || len(pending) != 0 {
		t.Fatalf("pending removals after LoadPersisted = %v, error = %v", pending, err)
	}
}

func TestRetryPendingRemovalRepeatedOwnedCleanup(t *testing.T) {
	setupRemovalTest(t)
	id := "9f893d92-5f69-4f74-8834-f8ae154bd940"
	serviceID := "backend"
	artifactDir, err := goBuildDirectory(id, serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(artifactDir, 0700); err != nil {
		t.Fatal(err)
	}
	owned := filepath.Join(artifactDir, "binary")
	if err := os.WriteFile(owned, []byte("owned"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writePendingRemovals([]pendingProjectRemoval{{ProjectID: id, Artifacts: []pendingRemovalArtifact{{ServiceID: serviceID, Kind: pendingArtifactGoBuild}}}}); err != nil {
		t.Fatal(err)
	}
	if err := retryPendingProjectRemovals(); err != nil {
		t.Fatal(err)
	}
	if err := retryPendingProjectRemovals(); err != nil {
		t.Fatalf("repeated cleanup failed: %v", err)
	}
	if _, err := os.Stat(owned); !os.IsNotExist(err) {
		t.Fatalf("owned artifact remains: %v", err)
	}
	if ids, err := pendingProjectRemovals(); err != nil || len(ids) != 0 {
		t.Fatalf("pending removals = %v, error = %v", ids, err)
	}
}

func TestPendingRemovalRetriesOwnedArtifactAfterRestart(t *testing.T) {
	dir := setupRemovalTest(t)
	id := "9f893d92-5f69-4f74-8834-f8ae154bd940"
	serviceID := "backend"
	artifactDir, err := goBuildDirectory(id, serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(artifactDir, 0700); err != nil {
		t.Fatal(err)
	}
	owned := filepath.Join(artifactDir, "binary")
	if err := os.WriteFile(owned, []byte("build"), 0600); err != nil {
		t.Fatal(err)
	}
	staticDir, err := buildArtifactDirectory(id, serviceID)
	if err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	output := filepath.Join(source, "dist")
	if err := os.Mkdir(output, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(output, "index.html"), []byte("artifact"), 0600); err != nil {
		t.Fatal(err)
	}
	artifact, err := process.StageStaticArtifact(source, output, staticDir, process.ArtifactLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if err := process.CacheStaticArtifact(artifact); err != nil {
		t.Fatal(err)
	}
	store, err := process.NewStaticArtifactStore(staticDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Discard(artifact); err != nil {
		t.Fatal(err)
	}
	staticOwned := artifact.Root
	pending := []pendingProjectRemoval{{ProjectID: id, Artifacts: []pendingRemovalArtifact{{ServiceID: serviceID, Kind: pendingArtifactGoBuild}, {ServiceID: serviceID, Kind: pendingArtifactStatic}}}}
	data, err := json.Marshal(pending)
	if err != nil {
		t.Fatal(err)
	}
	path, err := pendingRemovalPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	ResetForTesting(dir)
	if err := retryPendingProjectRemovals(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(artifactDir); !os.IsNotExist(err) {
		t.Fatalf("owned build directory remains: %v", err)
	}
	if _, err := os.Stat(filepath.Join(staticDir, ".localcloud-cache.json")); !os.IsNotExist(err) {
		t.Fatalf("static artifact restart reference remains: %v", err)
	}
	if _, err := os.Stat(staticOwned); !os.IsNotExist(err) {
		t.Fatalf("owned static artifact remains: %v", err)
	}
	if ids, err := pendingProjectRemovals(); err != nil || len(ids) != 0 {
		t.Fatalf("pending removals = %v, error = %v", ids, err)
	}
}

func TestPendingRemovalCleansSlashServiceIDByDigest(t *testing.T) {
	dir := setupRemovalTest(t)
	id := "9f893d92-5f69-4f74-8834-f8ae154bd940"
	serviceID := "nested/service"
	artifactDir, err := goBuildDirectory(id, serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(artifactDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(artifactDir, "binary"), []byte("owned"), 0600); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(dir, "go-builds", "nested", "service")
	if err := os.MkdirAll(sentinel, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(sentinel, "keep")
	if err := os.WriteFile(marker, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	pending := []pendingProjectRemoval{{ProjectID: id, Artifacts: []pendingRemovalArtifact{{ServiceID: serviceID, Kind: pendingArtifactGoBuild}}}}
	data, err := json.Marshal(pending)
	if err != nil {
		t.Fatal(err)
	}
	path, err := pendingRemovalPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := retryPendingProjectRemovals(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(artifactDir); !os.IsNotExist(err) {
		t.Fatalf("owned build directory remains: %v", err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "unrelated" {
		t.Fatalf("unrelated sentinel changed: data=%q error=%v", data, err)
	}
}

func TestPendingRemovalUsesBuildMapKeyForMalformedRecord(t *testing.T) {
	setupRemovalTest(t)
	projectID := "9f893d92-5f69-4f74-8834-f8ae154bd940"
	serviceID := "owned-service"
	arbitraryID := "untrusted/embedded-service"
	for _, id := range []string{serviceID, arbitraryID} {
		artifactDir, err := goBuildDirectory(projectID, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(artifactDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(artifactDir, "binary"), []byte("build"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	project := &Project{Builds: map[string]ServiceBuildRecord{
		serviceID:    {ServiceID: arbitraryID},
		"":           {ServiceID: "empty-key"},
		"bad\x00key": {ServiceID: "nul-key"},
	}}
	artifacts := pendingRemovalArtifacts(project)
	if len(artifacts) != 1 || artifacts[0].ServiceID != serviceID {
		t.Fatalf("pending artifacts = %#v", artifacts)
	}
	if err := recordPendingProjectRemoval(projectID, artifacts); err != nil {
		t.Fatal(err)
	}
	if err := retryPendingProjectRemovals(); err != nil {
		t.Fatal(err)
	}
	ownedDir, _ := goBuildDirectory(projectID, serviceID)
	if _, err := os.Stat(ownedDir); !os.IsNotExist(err) {
		t.Fatalf("key-owned artifact remains: %v", err)
	}
	untrustedDir, _ := goBuildDirectory(projectID, arbitraryID)
	if _, err := os.Stat(untrustedDir); err != nil {
		t.Fatalf("embedded ID artifact was touched: %v", err)
	}
}

func TestPendingRemovalRejectsNULArtifactServiceID(t *testing.T) {
	setupRemovalTest(t)
	path, err := pendingRemovalPath()
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(`[{"projectID":"9f893d92-5f69-4f74-8834-f8ae154bd940","artifacts":[{"serviceID":"bad\u0000id","kind":"go-build"}]}]`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := pendingProjectRemovals(); err == nil {
		t.Fatal("accepted NUL service ID in pending cleanup")
	}
	if err := writePendingRemovals([]pendingProjectRemoval{{ProjectID: "9f893d92-5f69-4f74-8834-f8ae154bd940", Artifacts: []pendingRemovalArtifact{{ServiceID: "bad\x00id", Kind: pendingArtifactGoBuild}}}}); err == nil {
		t.Fatal("wrote NUL service ID in pending cleanup")
	}
}

func setupRemovalVaultConsumer(t *testing.T, projectID, value string) (VaultItem, VaultConsumer) {
	t.Helper()
	consumer := VaultConsumer{ProjectID: projectID, ServiceID: "backend", EnvKey: "DATABASE_URL"}
	item, err := CreateVaultSecret("database", value, keyring.StorageModeSession)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keyring.DeleteSecret(vaultNamespace, vaultKey(item)) })
	if _, err := authorizeVaultConsumer(item.ID, consumer); err != nil {
		t.Fatal(err)
	}
	return item, consumer
}
func TestRemoveProjectClearsRecoveryAndVaultReferences(t *testing.T) {
	dir := setupRemovalTest(t)

	source := filepath.Join(dir, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(source, "app.js")
	if err := os.WriteFile(marker, []byte("user source"), 0600); err != nil {
		t.Fatal(err)
	}
	scan := testScan("remove-references")
	scan.ProjectPath = source
	id, err := RegisterProject(scan, testConfig(3402, 512))
	if err != nil {
		t.Fatal(err)
	}
	sharedConsumer := VaultConsumer{ProjectID: "another-project", ServiceID: "backend", EnvKey: "DATABASE_URL"}
	item, err := CreateVaultSecret("shared database", "shared-secret", keyring.StorageModeSession)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keyring.DeleteSecret(vaultNamespace, vaultKey(item)) })
	consumer := VaultConsumer{ProjectID: id, ServiceID: "backend", EnvKey: "DATABASE_URL"}
	for _, authorized := range []VaultConsumer{consumer, sharedConsumer} {
		if _, err := authorizeVaultConsumer(item.ID, authorized); err != nil {
			t.Fatal(err)
		}
	}
	if err := core.SaveConfig(&core.AppConfig{Recovery: &core.RecoveryConfig{
		DelaySeconds: 5,
		Projects:     []core.RecoveryProject{{ProjectID: id, Priority: "high"}, {ProjectID: "another-project", Priority: "normal"}},
	}}); err != nil {
		t.Fatal(err)
	}

	if err := RemoveProject(id); err != nil {
		t.Fatal(err)
	}
	ResetForTesting(dir)
	if err := LoadPersisted(); err != nil {
		t.Fatal(err)
	}
	if _, err := SnapshotProject(id); err == nil {
		t.Fatal("removed project returned after restart")
	}
	config, err := core.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(config.Recovery.Projects) != 1 || config.Recovery.Projects[0].ProjectID != "another-project" {
		t.Fatalf("recovery membership = %+v", config.Recovery.Projects)
	}
	vault, err := ListVaultSecrets()
	if err != nil || len(vault) != 1 || len(vault[0].Consumers) != 1 || vault[0].Consumers[0] != sharedConsumer {
		t.Fatalf("remaining vault consumers = %+v, error = %v", vault, err)
	}
	if value, err := resolveVaultSecret(item.ID, sharedConsumer.ProjectID, sharedConsumer.ServiceID, sharedConsumer.EnvKey); err != nil || value != "shared-secret" {
		t.Fatalf("shared credential lost: value=%q error=%v", value, err)
	}
	if _, err := keyring.GetSecret(vaultNamespace, vaultKey(item)); err != nil {
		t.Fatalf("vault secret was deleted: %v", err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "user source" {
		t.Fatalf("project source changed during removal: data=%q error=%v", data, err)
	}
}

func TestRemoveProjectRegistryWriteFailurePreservesCleanupReferences(t *testing.T) {
	setupRemovalTest(t)
	id, err := RegisterProject(testScan("remove-persist-failure"), testConfig(3405, 512))
	if err != nil {
		t.Fatal(err)
	}
	item, consumer := setupRemovalVaultConsumer(t, id, "still-authorized")
	if err := core.SaveConfig(&core.AppConfig{Recovery: &core.RecoveryConfig{Projects: []core.RecoveryProject{{ProjectID: id, Priority: "high"}}}}); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocker, []byte("blocker"), 0600); err != nil {
		t.Fatal(err)
	}
	SetStorageDir(filepath.Join(blocker, "projects"))

	if err := RemoveProject(id); err == nil {
		t.Fatal("removal ignored project persistence failure")
	}
	if _, err := SnapshotProject(id); err != nil {
		t.Fatalf("project was unregistered after registry write failure: %v", err)
	}
	config, err := core.LoadConfig()
	if err != nil || len(config.Recovery.Projects) != 1 || config.Recovery.Projects[0].ProjectID != id {
		t.Fatalf("recovery references changed after registry write failure: config=%+v error=%v", config, err)
	}
	if _, err := resolveVaultSecret(item.ID, id, consumer.ServiceID, consumer.EnvKey); err != nil {
		t.Fatalf("vault authorization changed after registry write failure: %v", err)
	}
}

func TestRemoveProjectPreservesProjectAndVaultReferencesWhenRecoveryConfigIsUnreadable(t *testing.T) {
	dir := setupRemovalTest(t)
	id, err := RegisterProject(testScan("remove-failure"), testConfig(3403, 512))
	if err != nil {
		t.Fatal(err)
	}
	item, consumer := setupRemovalVaultConsumer(t, id, "retained-secret")
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := RemoveProject(id); err == nil {
		t.Fatal("removal ignored unreadable recovery config")
	}
	if _, err := SnapshotProject(id); err != nil {
		t.Fatalf("project was unregistered after cleanup failure: %v", err)
	}
	if _, err := resolveVaultSecret(item.ID, id, consumer.ServiceID, consumer.EnvKey); err != nil {
		t.Fatalf("vault authorization was removed after cleanup failure: %v", err)
	}
}

func TestRemoveProjectPreservesProjectWhenVaultMetadataIsUnreadable(t *testing.T) {
	dir := setupRemovalTest(t)
	id, err := RegisterProject(testScan("remove-vault-failure"), testConfig(3404, 512))
	if err != nil {
		t.Fatal(err)
	}
	item, _ := setupRemovalVaultConsumer(t, id, "retained-secret")
	if err := os.WriteFile(filepath.Join(dir, "vault.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := RemoveProject(id); err == nil {
		t.Fatal("removal ignored unreadable vault metadata")
	}
	if _, err := SnapshotProject(id); err != nil {
		t.Fatalf("project was unregistered after cleanup failure: %v", err)
	}
	if _, err := core.LoadConfig(); err != nil {
		t.Fatalf("recovery config became unreadable after vault cleanup failure: %v", err)
	}
	if value, err := keyring.GetSecret(vaultNamespace, vaultKey(item)); err != nil || value != "retained-secret" {
		t.Fatalf("vault credential was deleted: value=%q error=%v", value, err)
	}
}

// Projects must survive an app restart: saved on change, removed on delete.
// Uses injected storage directory; works on Linux and Windows without mutating HOME.
func TestPersistenceRoundTrip(t *testing.T) {
	testDir := t.TempDir()
	ResetForTesting(testDir)
	core.SetStorageDir(testDir)
	t.Cleanup(core.ResetStorageDir)

	id, err := RegisterProject(testScan("persist"), testConfig(3401, 768))
	if err != nil {
		t.Fatal(err)
	}
	SetProjectRunning(id, nil)
	applyProcessExit(id, 0)

	path := filepath.Join(testDir, "projects.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("projects.json missing after register: %v", err)
	}
	if !strings.Contains(string(raw), id) {
		t.Fatal("saved file does not contain the project ID")
	}
	if !strings.Contains(string(raw), "\"memoryMB\": 768") {
		t.Fatalf("saved config wrong: %s", raw)
	}

	RemoveProject(id)
	if raw, err := os.ReadFile(path); err == nil && strings.Contains(string(raw), id) {
		t.Fatal("removed project still present on disk")
	}
}

// Sentinel isolation: test that register, update, and remove never touch any
// directories or files outside the injected storage directory.
func TestProjectsSentinelIsolation(t *testing.T) {
	sentinelDir := t.TempDir()
	sentinelFile := filepath.Join(sentinelDir, "sentinel.txt")
	if err := os.WriteFile(sentinelFile, []byte("sentinel-data"), 0600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	setupRemovalTest(t)

	id, err := RegisterProject(testScan("sentinel-proj"), testConfig(3501, 512))
	if err != nil {
		t.Fatalf("RegisterProject: %v", err)
	}

	if err := UpdateProjectConfig(id, testConfig(3502, 1024)); err != nil {
		t.Fatalf("UpdateProjectConfig: %v", err)
	}

	if err := RemoveProject(id); err != nil {
		t.Fatalf("RemoveProject: %v", err)
	}

	// 1. Sentinel must be completely untouched
	content, err := os.ReadFile(sentinelFile)
	if err != nil || string(content) != "sentinel-data" {
		t.Fatalf("sentinel corrupted or altered: err=%v content=%q", err, string(content))
	}

	// 2. Sentinel dir must contain ONLY the sentinel file
	entries, err := os.ReadDir(sentinelDir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "sentinel.txt" {
		t.Fatalf("unexpected files created in sentinel dir: %+v", entries)
	}
}

// Failure-path tests: persistence write failures and corrupt JSON.
func TestPersistenceFailurePaths(t *testing.T) {
	// 1. Uncreatable/unwritable directory
	tempDir := t.TempDir()
	// Create a regular file where a directory would be expected
	blockingFile := filepath.Join(tempDir, "blocked")
	if err := os.WriteFile(blockingFile, []byte("blocker"), 0600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	// Try using blockingFile/sub as storageDir (impossible because blockingFile is a file)
	impossibleDir := filepath.Join(blockingFile, "sub")
	ResetForTesting(impossibleDir)

	_, err := RegisterProject(testScan("fail-proj"), testConfig(3601, 256))
	if err == nil {
		t.Fatal("expected RegisterProject to fail with impossible storage directory, got nil")
	}

	// In-memory registry must be clean (rolled back)
	projects := ListProjects()
	if len(projects) != 0 {
		t.Fatalf("expected registry to be rolled back, found %d projects", len(projects))
	}

	// 2. Corrupt JSON in projects.json
	validStorage := t.TempDir()
	corruptPath := filepath.Join(validStorage, "projects.json")
	if err := os.WriteFile(corruptPath, []byte("{invalid json corrupt content"), 0600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	ResetForTesting(validStorage)

	if err := LoadPersisted(); err == nil {
		t.Fatal("expected LoadPersisted to fail on corrupt projects.json, got nil")
	}

	// The corrupt file bytes must be preserved, not overwritten or wiped
	corruptBytes, err := os.ReadFile(corruptPath)
	if err != nil || string(corruptBytes) != "{invalid json corrupt content" {
		t.Fatalf("expected corrupt file bytes to be preserved, got: %q", string(corruptBytes))
	}
}

// Slice 04: Double start on an already starting/running/stopping project must be rejected.
func TestStartProjectDoubleStartRejected(t *testing.T) {
	ResetForTesting(t.TempDir())

	id, err := RegisterProject(testScan("double-start"), testConfig(3701, 256))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)

	// Simulate running
	SetProjectRunning(id, nil)

	// Attempting to StartProject on running project must return an error
	err = StartProject(id, nil, nil, nil, nil, nil)
	if err == nil {
		t.Fatal("expected StartProject on running project to fail, got nil")
	}
	if !strings.Contains(err.Error(), "already running") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

// Slice 04: Stopping an already-stopped project must be an idempotent no-op.
func TestStopProjectIdempotent(t *testing.T) {
	ResetForTesting(t.TempDir())

	id, err := RegisterProject(testScan("idempotent-stop"), testConfig(3702, 256))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)

	p, err := GetProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != StatusStopped {
		t.Fatalf("initial status = %q, want %q", p.Status, StatusStopped)
	}

	// First stop on stopped project
	if err := StopProject(id); err != nil {
		t.Fatalf("StopProject failed: %v", err)
	}

	// Second stop on stopped project
	if err := StopProject(id); err != nil {
		t.Fatalf("second StopProject failed: %v", err)
	}

	// Non-existent project stop should return error
	if err := StopProject("non-existent-id"); err == nil {
		t.Fatal("expected StopProject on non-existent project to fail")
	}
}

// Slice 04: Stale callbacks from an old runID must NOT modify current project state.
func TestRunIDCallbackIsolation(t *testing.T) {
	ResetForTesting(t.TempDir())

	id, err := RegisterProject(testScan("runid-isolation"), testConfig(3703, 256))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)

	p, _ := GetProject(id)
	p.RunID = "run_new_123"
	p.Status = StatusRunning
	p.ProcessStatus = "running"
	p.HealthStatus = "healthy"

	// 1. Stale exit callback with old run ID
	applyProcessExitWithRunID(id, "run_old_999", 1)
	p, _ = GetProject(id)
	if p.ProcessStatus != "running" || p.Status != StatusRunning {
		t.Fatalf("stale exit callback altered status: processStatus=%q status=%q", p.ProcessStatus, p.Status)
	}

	// 2. Stale OOM callback with old run ID
	MarkProjectOOMWithRunID(id, "run_old_999")
	p, _ = GetProject(id)
	if p.ProcessStatus != "running" || p.Status != StatusRunning {
		t.Fatalf("stale OOM callback altered status: processStatus=%q status=%q", p.ProcessStatus, p.Status)
	}

	// 3. Stale tunnel callback with old run ID
	UpdateProjectTunnelWithRunID(id, "run_old_999", "FAILED", "")
	p, _ = GetProject(id)
	if p.PublishingStatus == "failed" {
		t.Fatalf("stale tunnel callback altered publishing status: %q", p.PublishingStatus)
	}

	// Matching run ID DOES update state
	applyProcessExitWithRunID(id, "run_new_123", 0)
	p, _ = GetProject(id)
	if p.ProcessStatus != "exited" || p.Status != StatusStopped {
		t.Fatalf("matching runID exit callback did not transition: processStatus=%q status=%q", p.ProcessStatus, p.Status)
	}
}

// Slice 04: Tunnel failure must NEVER set ProcessStatus = 'failed' or project.Status = StatusError.
func TestTunnelFailureDecoupledFromProcess(t *testing.T) {
	ResetForTesting(t.TempDir())

	id, err := RegisterProject(testScan("tunnel-decouple"), testConfig(3704, 256))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)

	p, _ := GetProject(id)
	p.RunID = "run_test_456"
	p.Status = StatusRunning
	p.ProcessStatus = "running"
	p.HealthStatus = "healthy"

	// Tunnel fails
	UpdateProjectTunnelWithRunID(id, "run_test_456", "FAILED", "")
	p, _ = GetProject(id)

	// ProcessStatus must remain running; PublishingStatus becomes failed
	if p.ProcessStatus != "running" {
		t.Fatalf("ProcessStatus corrupted by tunnel failure: %q", p.ProcessStatus)
	}
	if p.Status != StatusRunning {
		t.Fatalf("Status corrupted by tunnel failure: %q", p.Status)
	}
	if p.PublishingStatus != "failed" {
		t.Fatalf("PublishingStatus want 'failed', got: %q", p.PublishingStatus)
	}
	if p.TunnelStatus != "FAILED" {
		t.Fatalf("TunnelStatus want 'FAILED', got: %q", p.TunnelStatus)
	}
}

// Slice 04: Two projects where stopping one leaves the other completely untouched.
func TestTwoProjectsIndependentIsolation(t *testing.T) {
	ResetForTesting(t.TempDir())

	id1, err := RegisterProject(testScan("proj-1"), testConfig(3705, 256))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id1)

	id2, err := RegisterProject(testScan("proj-2"), testConfig(3706, 256))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id2)

	// Set both running
	p1, _ := GetProject(id1)
	p1.RunID = "run_p1"
	p1.Status = StatusRunning
	p1.ProcessStatus = "running"
	p1.PublishingStatus = "connected"
	p1.TunnelStatus = "CONNECTED"
	p1.TunnelURL = "https://p1.trycloudflare.com"

	p2, _ := GetProject(id2)
	p2.RunID = "run_p2"
	p2.Status = StatusRunning
	p2.ProcessStatus = "running"
	p2.PublishingStatus = "connected"
	p2.TunnelStatus = "CONNECTED"
	p2.TunnelURL = "https://p2.trycloudflare.com"

	// Stop project 1
	if err := StopProject(id1); err != nil {
		t.Fatalf("StopProject(id1) failed: %v", err)
	}

	// Project 1 is stopped
	p1After, _ := GetProject(id1)
	if p1After.Status != StatusStopped || p1After.ProcessStatus != "stopped" {
		t.Fatalf("project 1 not stopped: status=%q processStatus=%q", p1After.Status, p1After.ProcessStatus)
	}

	// Project 2 must be completely unchanged and still running
	p2After, _ := GetProject(id2)
	if p2After.Status != StatusRunning || p2After.ProcessStatus != "running" {
		t.Fatalf("project 2 was affected by stopping project 1: status=%q processStatus=%q", p2After.Status, p2After.ProcessStatus)
	}
	if p2After.TunnelURL != "https://p2.trycloudflare.com" || p2After.PublishingStatus != "connected" {
		t.Fatalf("project 2 tunnel affected: %q %q", p2After.TunnelURL, p2After.PublishingStatus)
	}
}

// Slice 04: ShutdownAllProjects stops all projects in any state.
func TestShutdownAllProjects(t *testing.T) {
	ResetForTesting(t.TempDir())

	id1, _ := RegisterProject(testScan("shut-1"), testConfig(3801, 256))
	id2, _ := RegisterProject(testScan("shut-2"), testConfig(3802, 256))
	defer RemoveProject(id1)
	defer RemoveProject(id2)

	p1, _ := GetProject(id1)
	p1.Status = StatusRunning
	p1.ProcessStatus = "running"

	p2, _ := GetProject(id2)
	p2.Status = StatusLaunching
	p2.ProcessStatus = "starting"

	if err := ShutdownAllProjects(t.Context()); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{id1, id2} {
		p, _ := GetProject(id)
		if p.Status != StatusStopped || p.ProcessStatus != "stopped" {
			t.Fatalf("project %s not stopped after shutdown: status=%q processStatus=%q", id, p.Status, p.ProcessStatus)
		}
	}
}

func TestShutdownRejectsNewRuns(t *testing.T) {
	previous := getRootContext()
	ctx, cancel := context.WithCancel(t.Context())
	SetRootContext(ctx)
	t.Cleanup(func() { cancel(); SetRootContext(previous) })
	r04Reset(t)
	root := t.TempDir()
	id := r04Register(t, r04StaticConfig(t, root, false))
	cancel()
	if _, err := RegisterProject(testScan("late-registration"), testConfig(3805, 256)); !errors.Is(err, context.Canceled) {
		t.Fatalf("register after shutdown: %v", err)
	}
	if err := StartApplication(id, ApplicationCallbacks{BuildMissing: true}); !errors.Is(err, context.Canceled) {
		t.Fatalf("start after shutdown: %v", err)
	}
	if state := r04State(t, id); state.RunID != "" || state.ProcessStatus != "stopped" {
		t.Fatalf("canceled desktop reserved a new run: %+v", state)
	}
}

func TestShutdownDeadlineDoesNotWaitForBlockedProject(t *testing.T) {
	ResetForTesting(t.TempDir())
	blocked, err := RegisterProject(testScan("blocked"), testConfig(3803, 256))
	if err != nil {
		t.Fatal(err)
	}
	other, err := RegisterProject(testScan("other"), testConfig(3804, 256))
	if err != nil {
		t.Fatal(err)
	}
	startup := make(chan struct{})
	registry.mu.Lock()
	p := registry.projects[blocked]
	p.startupDone, p.ProcessStatus = startup, "starting"
	registry.projects[other].ProcessStatus = "running"
	registry.mu.Unlock()
	t.Cleanup(func() {
		close(startup)
		_ = StopProject(blocked)
	})
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := ShutdownAllProjects(ctx); err == nil || !strings.Contains(err.Error(), blocked) {
		t.Fatalf("shutdown did not identify the unfinished project: %v", err)
	}
	if p, err := SnapshotProject(other); err != nil || p.ProcessStatus != "stopped" {
		t.Fatalf("blocked project prevented sibling cleanup: %+v, %v", p, err)
	}
}

// Slice 08: Local-only mode (default) starts the dev server without starting any tunnel.
func TestSavedPublishingDoesNotExposeOrdinaryStart(t *testing.T) {
	ResetForTesting(t.TempDir())

	projDir := t.TempDir()
	pkgJSON := `{"name":"local-only","version":"1.0.0","scripts":{"dev":"node -e 'setInterval(()=>{}, 1000)'"}}`
	if err := os.WriteFile(filepath.Join(projDir, "package.json"), []byte(pkgJSON), 0644); err != nil {
		t.Fatal(err)
	}

	scan := testScan("local-only-project")
	scan.ProjectPath = projDir
	runCfg := testConfig(3901, 256)
	runCfg.ProjectPath = projDir

	cfg := ProjectConfig{
		Run:        runCfg,
		Health:     DefaultHealthConfig(),
		Publishing: PublishingConfig{Mode: PublishingModeTemporary},
	}
	id, err := RegisterProjectWithConfig(scan, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)

	tunnelCalled := false
	err = StartProject(
		id,
		func(projectID string, lines []string) {},
		func(projectID string, ramMB int64, cpuPercent float64, timestamp int64) {},
		func(projectID string, memoryLimit int64) {},
		func(projectID, status, url string, err error) {
			tunnelCalled = true
		},
		func(projectID, event string, data map[string]interface{}) {},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer StopProject(id)

	p, err := GetProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if p.PublishingStatus != "disconnected" || p.Config.Publishing.Mode != PublishingModeTemporary || tunnelCalled {
		t.Fatalf("ordinary start exposed saved publication: %q, %v", p.PublishingStatus, tunnelCalled)
	}
}

// R02 regression: savePersisted uses RLock, so calling it concurrently with
// registry mutations (which use Lock) must not deadlock. This test uses the
// race detector (go test -race) to surface any data race.
func TestSavePersistedDoesNotDeadlock(t *testing.T) {
	ResetForTesting(t.TempDir())

	id, err := RegisterProject(testScan("deadlock-check"), testConfig(4001, 256))
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			_ = registry.savePersisted()
		}
	}()

	// Concurrent mutations while savePersisted runs
	for i := 0; i < 50; i++ {
		UpdateProjectStats(id, int64(100+i), float64(10+i))
	}
	<-done
}

// R14 regression: UpdateProjectConfig must preserve the existing Framework
// field when the incoming config has an empty Framework.
func TestUpdateProjectConfigPreservesFramework(t *testing.T) {
	ResetForTesting(t.TempDir())

	scan := testScan("framework-preserve")
	cfg := testConfig(4101, 256)
	cfg.Framework = "vite"

	id, err := RegisterProject(scan, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveProject(id)

	// Update without Framework field (empty string)
	newCfg := testConfig(4102, 512)
	newCfg.Framework = "" // Frontend may not send this
	if err := UpdateProjectConfig(id, newCfg); err != nil {
		t.Fatal(err)
	}

	p, err := GetProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Config.Run.Framework != "vite" {
		t.Fatalf("Framework lost: got %q, want %q", p.Config.Run.Framework, "vite")
	}
	if p.Config.Run.Port != 4102 {
		t.Fatalf("Port not updated: got %d, want 4102", p.Config.Run.Port)
	}
	if p.Config.Run.MemoryMB != 512 {
		t.Fatalf("MemoryMB not updated: got %d, want 512", p.Config.Run.MemoryMB)
	}
}

// Recheck regression: savePersisted must commit the new revision back to the
// registry after a successful atomic write. Two consecutive saves must produce
// strictly increasing revision values in the on-disk envelope.
func TestPersistRevisionAdvances(t *testing.T) {
	testDir := t.TempDir()
	ResetForTesting(testDir)

	_, err := RegisterProject(testScan("rev-check"), testConfig(4201, 256))
	if err != nil {
		t.Fatal(err)
	}

	// RegisterProject already calls savePersisted internally.
	// Read the first revision from disk.
	path := filepath.Join(testDir, "projects.json")

	data1, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var env1 ProjectsEnvelope
	if err := json.Unmarshal(data1, &env1); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if env1.Revision < 1 {
		t.Fatalf("first revision should be >= 1, got %d", env1.Revision)
	}

	// Trigger a second save by updating config
	registry.mu.RLock()
	var firstID string
	for id := range registry.projects {
		firstID = id
		break
	}
	registry.mu.RUnlock()

	if err := UpdateProjectConfig(firstID, testConfig(4202, 512)); err != nil {
		t.Fatal(err)
	}

	data2, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var env2 ProjectsEnvelope
	if err := json.Unmarshal(data2, &env2); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if env2.Revision <= env1.Revision {
		t.Fatalf("second revision (%d) must be greater than first (%d)", env2.Revision, env1.Revision)
	}
}
