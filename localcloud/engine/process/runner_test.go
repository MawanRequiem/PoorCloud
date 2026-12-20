package process

import (
	"fmt"
	"io"
	"reflect"
	"testing"
	"time"
)

func TestAppendProcessEnvOverridesOwnedKeys(t *testing.T) {
	got := appendProcessEnv([]string{"PATH=/bin", "PORT=80", "NODE_ENV=production", "PORT=81"}, "PORT=4321", "NODE_ENV=development")
	want := []string{"PATH=/bin", "PORT=4321", "NODE_ENV=development"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("appendProcessEnv() = %#v, want %#v", got, want)
	}
}

// drain collects all lines from the merged channel until it closes or timeout.
func drain(t *testing.T, ch <-chan string, want int) []string {
	t.Helper()
	var got []string
	deadline := time.After(3 * time.Second)
	for len(got) < want {
		select {
		case line, ok := <-ch:
			if !ok {
				return got
			}
			got = append(got, line)
		case <-deadline:
			t.Fatalf("timed out waiting for lines; got %d/%d: %v", len(got), want, got)
		}
	}
	return got
}

// Regression: stderr must be drained while stdout is still open.
// The old io.MultiReader(stdout, stderr) implementation only reads stderr
// after stdout reaches EOF, so a long-running server that writes >64KB to
// stderr blocks forever and its stderr logs never reach the UI.
func TestMergeLogStreamsDeliversStderrWhileStdoutOpen(t *testing.T) {
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()

	ch := mergeLogStreams(stdoutR, stderrR)

	// Write stderr lines but keep stdout OPEN (no EOF), like a live dev server.
	for i := 0; i < 3; i++ {
		if _, err := fmt.Fprintf(stderrW, "err-line-%d\n", i); err != nil {
			t.Fatal(err)
		}
	}

	got := drain(t, ch, 3)
	for i, line := range got {
		want := fmt.Sprintf("err-line-%d", i)
		if line != want {
			t.Fatalf("line %d = %q, want %q", i, line, want)
		}
	}

	// Cleanup: close pipes so goroutines exit.
	stdoutW.Close()
	stderrW.Close()
}

// Both streams interleave into one channel and close() happens exactly once
// after both readers hit EOF.
func TestMergeLogStreamsDeliversBothStreamsAndCloses(t *testing.T) {
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()

	ch := mergeLogStreams(stdoutR, stderrR)

	go func() {
		fmt.Fprintln(stdoutW, "out-1")
		fmt.Fprintln(stderrW, "err-1")
		fmt.Fprintln(stdoutW, "out-2")
		stdoutW.Close()
		stderrW.Close()
	}()

	seen := map[string]bool{}
	for line := range ch { // must terminate => channel closed exactly once
		seen[line] = true
	}
	for _, want := range []string{"out-1", "err-1", "out-2"} {
		if !seen[want] {
			t.Fatalf("missing line %q; got %v", want, seen)
		}
	}
}

// Regression: exit code 137 (SIGKILL, cgroup OOM) is OOM, but 139 (SIGSEGV)
// is a plain crash and must NOT be reported as an out-of-memory event.
func TestClassifyExit(t *testing.T) {
	cases := []struct {
		code int
		want string
	}{
		{0, "process-exit"},
		{1, "process-exit"},
		{137, "process-oom"},
		{139, "process-exit"},
	}
	for _, c := range cases {
		if got := classifyExit(c.code); got != c.want {
			t.Errorf("classifyExit(%d) = %q, want %q", c.code, got, c.want)
		}
	}
}
