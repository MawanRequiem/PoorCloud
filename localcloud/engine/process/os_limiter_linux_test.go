package process

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLinuxFallbackPreservesUnrequestedLimits(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "sleep", "10")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	pid := cmd.Process.Pid
	limits := func() string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "limits"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before := limits()
	if err := applyPosixLimits(pid, 0, 1); err != nil {
		t.Fatal(err)
	}
	if limits() != before {
		t.Fatal("CPU-only fallback changed memory limits")
	}
	if err := applyPosixLimits(pid, 128, 0); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(limits(), "134217728") {
		t.Fatal("memory cap not applied")
	}
	if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxLimiterDoesNotWaitForExitedChild(t *testing.T) {
	if os.Getenv("POORCLOUD_TEST_CGROUP") != "1" {
		t.Skip("requires a delegated user systemd manager")
	}
	cfg := commandHelperConfig(t, "fail")
	cfg.CPUCores = 1
	started := time.Now()
	run, err := StartCommand(t.Context(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if code := WaitCommand(run); code != 3 {
		t.Fatalf("exit code = %d", code)
	}
	if elapsed := time.Since(started); elapsed >= 2*time.Second {
		t.Fatalf("exited child blocked startup: %s", elapsed)
	}
}

func TestLiveDelegatedCgroup(t *testing.T) {
	if os.Getenv("POORCLOUD_TEST_CGROUP") != "1" {
		t.Skip("requires a user systemd manager with delegated CPU and memory controllers")
	}
	cfg := commandHelperConfig(t, "sleep")
	cfg.MemoryMB, cfg.CPUCores = 128, 0.5
	run, err := StartCommand(t.Context(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { StopCommand(run) })
	if !run.SupportsLiveCPUCap(0.25) || !run.SupportsLiveMemoryCap() {
		t.Fatalf("limits not enforced: %+v", run.limits)
	}
	if _, err := verifyOwnedCgroup(os.Getpid()); err == nil {
		t.Fatal("unrelated process accepted")
	}
	group, err := verifyOwnedCgroup(run.PID)
	if err != nil {
		t.Fatal(err)
	}
	check := func(name, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(group, name))
		if err != nil || strings.TrimSpace(string(got)) != want {
			t.Fatalf("%s = %q, want %q: %v", name, got, want, err)
		}
	}
	check("cpu.max", "50000 100000")
	check("memory.max", "134217728")
	if err := run.SetLiveCPUCap(0.25); err != nil {
		t.Fatal(err)
	}
	if err := run.SetLiveMemoryCap(256); err != nil {
		t.Fatal(err)
	}
	check("cpu.max", "25000 100000")
	check("memory.max", "268435456")
	if err := run.SetLiveMemoryCap(1); err == nil {
		t.Fatal("accepted a cap below observed usage")
	}
	check("memory.max", "268435456")
	if err := run.SetLiveMemoryCap(128); err != nil {
		t.Fatal(err)
	}
	check("memory.max", "134217728")
	StopCommand(run)
	if _, err := verifyOwnedCgroup(run.PID); err == nil {
		t.Fatal("exited owner still verified")
	}
	if run.SetLiveCPUCap(0.5) == nil || run.SetLiveMemoryCap(256) == nil {
		t.Fatal("updated an exited process owner")
	}
}
