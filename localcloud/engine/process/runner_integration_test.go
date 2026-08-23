//go:build linux

package process

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// End-to-end regression for two bugs at once:
//  1. RunConfig.Runtime="node" produced `node run start` (invalid CLI) so
//     every project crashed on machines without bun. Node projects must run
//     through their package manager (npm).
//  2. stderr was never drained while stdout stayed open, so err-line would
//     never reach LogChan.
func TestRunDevServerRunsNodeProjectAndCapturesBothStreams(t *testing.T) {
	npmPath, err := exec.LookPath("npm")
	if err != nil {
		t.Skip("npm not available")
	}
	_ = npmPath

	dir := t.TempDir()
	script := `{"name":"t","version":"0.0.0","scripts":{"start":"echo out-line && echo err-line 1>&2"}}`
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(script), 0644); err != nil {
		t.Fatal(err)
	}

	cfg := RunConfig{
		ProjectPath: dir,
		Runtime:     "node",
		ScriptName:  "start",
		Port:        3457,
		MemoryMB:    256,
		CPUCores:    1,
	}

	eventsMu := &sync.Mutex{}
	events := map[string]interface{}{}
	rp, err := RunDevServer(context.Background(), cfg, func(event string, data interface{}) {
		eventsMu.Lock()
		events[event] = data
		eventsMu.Unlock()
	})
	if err != nil {
		t.Fatalf("RunDevServer failed: %v", err)
	}
	defer StopDevServer(rp)

	want := map[string]bool{"out-line": false, "err-line": false}
	deadline := time.After(10 * time.Second)
	for len(want) > 0 {
		select {
		case line, ok := <-rp.LogChan:
			if !ok && len(want) > 0 {
				for lineW, seen := range want {
					if !seen {
						t.Fatalf("log stream closed before seeing %q", lineW)
					}
				}
				return
			}
			delete(want, line)
		case <-deadline:
			eventsMu.Lock()
			snapshot := fmt.Sprintf("%v", events)
			eventsMu.Unlock()
			t.Fatalf("timeout; missing lines: %v (events=%s)", want, snapshot)
		}
	}
}
