//go:build unix

package process

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestArtifactStagingRejectsFIFOWithoutHanging(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	output := writeArtifactOutput(t, root, map[string]string{"index.html": "safe"})
	fifo := filepath.Join(output, "pipe")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Skipf("FIFO unavailable: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := StageStaticArtifact(root, output, base, ArtifactLimits{})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected FIFO to be rejected")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("staging hung on FIFO")
	}
	if count := artifactDirectoryCount(t, base); count != 0 {
		t.Fatalf("failed stage left %d directories", count)
	}
}
