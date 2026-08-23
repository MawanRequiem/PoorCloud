//go:build linux

package process

import (
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// Regression: IsProcessRunning used Signal(nil), which always errors on Unix,
// so the function returned false even for live processes.
func TestIsProcessRunning(t *testing.T) {
	if !IsProcessRunning(os.Getpid()) {
		t.Fatal("current process must be reported as running")
	}

	cmd := exec.Command("sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid

	if !IsProcessRunning(pid) {
		t.Fatal("started sleep process must be reported as running")
	}

	killProcessGroup(pid)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("process did not die after killProcessGroup")
	}

	if IsProcessRunning(pid) {
		t.Fatal("killed process must be reported as not running")
	}
}

// Regression: stopping a project cancelled only the parent context, which
// kills just the direct child (npm/bun). With Setpgid the dev server and its
// whole subtree sit in their own process group, so the group must be killed
// or children survive as orphans.
func TestKillProcessGroupTerminatesGroupLeader(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid

	start := time.Now()
	killProcessGroup(pid)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("killProcessGroup did not terminate the process within 3s")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("killProcessGroup took too long; expected immediate SIGKILL")
	}
}
