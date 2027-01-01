package process

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowsCommandOwnershipHelper(t *testing.T) {
	mode := os.Getenv("POORCLOUD_WINDOWS_OWNERSHIP_HELPER")
	if mode != "parent" && mode != "child" {
		return
	}
	marker := os.Getenv("POORCLOUD_WINDOWS_OWNERSHIP_MARKER")
	if mode == "child" {
		_ = os.WriteFile(marker+".pid", []byte(strconv.Itoa(os.Getpid())), 0600)
		_ = os.WriteFile(marker, []byte("ready"), 0600)
		time.Sleep(30 * time.Second)
		return
	}
	gate := marker + ".admitted"
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(gate); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("command was not admitted")
		}
		time.Sleep(10 * time.Millisecond)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "-test.run=^TestWindowsCommandOwnershipHelper$")
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "POORCLOUD_WINDOWS_OWNERSHIP_HELPER=") && !strings.HasPrefix(entry, "POORCLOUD_WINDOWS_OWNERSHIP_MARKER=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "POORCLOUD_WINDOWS_OWNERSHIP_HELPER=child", "POORCLOUD_WINDOWS_OWNERSHIP_MARKER="+marker)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
}

func TestStopCommandWaitsForOwnedChildTermination(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "child-ready")
	pidPath := marker + ".pid"
	childHandles := make(chan windows.Handle, 1)
	cleanupResults := make(chan uint32, 1)
	cfg := commandHelperConfig(t, "sleep")
	cfg.Args = []string{"-test.run=^TestWindowsCommandOwnershipHelper$"}
	cfg.Env["POORCLOUD_WINDOWS_OWNERSHIP_HELPER"] = "parent"
	cfg.Env["POORCLOUD_WINDOWS_OWNERSHIP_MARKER"] = marker
	cfg.Cleanup = func() {
		select {
		case handle := <-childHandles:
			result, err := windows.WaitForSingleObject(handle, 0)
			if err != nil {
				cleanupResults <- ^uint32(0)
			} else {
				cleanupResults <- result
			}
		default:
			cleanupResults <- ^uint32(0)
		}
	}
	run, err := StartCommand(context.Background(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer StopCommand(run)
	if err := os.WriteFile(marker+".admitted", []byte("admitted"), 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("owned child was not ready before timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	data, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.ParseUint(string(data), 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	childHandle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatalf("open owned child %d: %v", pid, err)
	}
	childHandles <- childHandle
	defer windows.CloseHandle(childHandle)
	StopCommand(run)
	select {
	case result := <-cleanupResults:
		if result != uint32(windows.WAIT_OBJECT_0) {
			t.Fatalf("cleanup observed owned child still running (wait result %d)", result)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cleanup did not report child status")
	}
}

func TestNaturalCommandExitReleasesWindowsJob(t *testing.T) {
	for _, helper := range []string{"output", "fail"} {
		t.Run(helper, func(t *testing.T) {
			run, err := StartCommand(context.Background(), commandHelperConfig(t, helper), nil)
			if err != nil {
				t.Fatal(err)
			}
			WaitCommand(run)
			if _, retained := activeJobs.Load(run.PID); retained {
				cleanupWindowsJob(run.PID)
				t.Fatalf("job for completed child %d was not released", run.PID)
			}
		})
	}
}
