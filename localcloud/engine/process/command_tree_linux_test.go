//go:build linux

package process

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCommandCancellationTerminatesDescendantTree(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rc, err := StartCommand(ctx, CommandConfig{
		Executable: executable,
		Args:       []string{"-test.run=^TestCommandTreeHelper$"},
		WorkDir:    "/",
		Env:        map[string]string{"POORCLOUD_TREE_HELPER": "1"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer StopCommand(rc)

	var childPID int
	deadline := time.After(5 * time.Second)
	for childPID == 0 {
		select {
		case line := <-rc.LogChan:
			if value, ok := strings.CutPrefix(line, "DESCENDANT:"); ok {
				childPID, err = strconv.Atoi(strings.TrimSpace(value))
				if err != nil {
					t.Fatal(err)
				}
			}
		case <-deadline:
			t.Fatal("descendant readiness log was not retained")
		}
	}
	cancel()
	StopCommand(rc)

	finalDeadline := time.Now().Add(3 * time.Second)
	for {
		if err := syscall.Kill(childPID, 0); err == syscall.ESRCH {
			break
		}
		if time.Now().After(finalDeadline) {
			t.Fatalf("descendant %d survived cancellation", childPID)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCommandTreeHelper(t *testing.T) {
	if os.Getenv("POORCLOUD_TREE_HELPER") != "1" {
		return
	}
	child := exec.Command("sleep", "10")
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(4)
	}
	fmt.Fprintf(os.Stdout, "DESCENDANT:%d\n", child.Process.Pid)
}
