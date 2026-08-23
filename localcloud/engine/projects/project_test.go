package projects

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"localcloud/engine/process"
	"localcloud/engine/scanner"
)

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

// Regression: when a dev server exited, nothing updated the registry, so the
// project stayed "running" forever and the frontend never learned of the exit.
func TestApplyProcessExitTransitionsStatus(t *testing.T) {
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

// Projects must survive an app restart: saved on change, removed on delete.
func TestPersistenceRoundTrip(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG_CONFIG_HOME isolation is Linux-specific")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	id, err := RegisterProject(testScan("persist"), testConfig(3401, 768))
	if err != nil {
		t.Fatal(err)
	}
	SetProjectRunning(id, nil)
	applyProcessExit(id, 0)

	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "localcloud", "projects.json")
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
