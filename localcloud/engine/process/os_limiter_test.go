package process

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestApplyLimitsCurrentProcess(t *testing.T) {
	pid := os.Getpid()
	res := ApplyLimits(pid, 2048, 2.0)
	if res.Status != "enforced" && res.Status != "partial" && res.Status != "unavailable" {
		t.Fatalf("unexpected limiter status: %s", res.Status)
	}
	if res.Method == "" {
		t.Fatalf("expected non-empty limiter method")
	}
}

func TestLiveCPUCapOnOwnedWindowsJob(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows Job Object acceptance")
	}
	cfg := commandHelperConfig(t, "sleep")
	cfg.CPUCores = 0.5
	run, err := StartCommand(context.Background(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { StopCommand(run) })
	if err := run.SetLiveCPUCap(0.25); err != nil {
		t.Fatal(err)
	}
	StopCommand(run)
	if err := run.SetLiveCPUCap(0.5); err == nil {
		t.Fatal("updated cap on an exited owner")
	}
}

func TestLiveWindowsMemoryCap(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows Job Object acceptance")
	}
	cfg := commandHelperConfig(t, "sleep")
	cfg.MemoryMB = 128
	run, err := StartCommand(context.Background(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { StopCommand(run) })
	if err := run.SetLiveMemoryCap(256); err != nil {
		t.Fatal(err)
	}
	if err := run.SetLiveMemoryCap(128); err != nil {
		t.Fatal(err)
	}
	if err := run.SetLiveMemoryCap(0); err == nil {
		t.Fatal("invalid cap accepted")
	}
	if err := run.SetLiveMemoryCap(1); err == nil {
		t.Fatal("RAM cap below observed job commit accepted")
	}
	StopCommand(run)
	if err := run.SetLiveMemoryCap(256); err == nil {
		t.Fatal("exited owner accepted")
	}
}

func TestLiveCgroupCPUCapPreservesExistingPeriod(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cpu.max")
	if err := os.WriteFile(path, []byte("12500 50000\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := setCgroupCPUCap(path, 0.75); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "37500 50000" {
		t.Fatalf("cpu.max = %q, %v", got, err)
	}
}

func TestApplyLimitsInvalidPID(t *testing.T) {
	// A nonexistent PID should return an error or handle gracefully
	res := ApplyLimits(-99999, 1024, 1.0)
	if res.Status == "enforced" {
		t.Fatalf("did not expect enforced status on invalid PID -99999")
	}
}
