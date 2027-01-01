package process

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeArtifactOutput(t *testing.T, root string, files map[string]string) string {
	t.Helper()
	output := filepath.Join(root, "dist")
	for name, contents := range files {
		path := filepath.Join(output, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return output
}

func stageArtifactFixture(t *testing.T, root, base, contents string, limits ArtifactLimits) *StaticArtifact {
	t.Helper()
	output := writeArtifactOutput(t, root, map[string]string{"index.html": contents})
	artifact, err := StageStaticArtifact(root, output, base, limits)
	if err != nil {
		t.Fatalf("StageStaticArtifact failed: %v", err)
	}
	return artifact
}

func setArtifactFSHooks(t *testing.T, childOpen func(string), regularOpen func(string), copyStart func(string)) func() {
	t.Helper()
	artifactFSHooks.mu.Lock()
	oldChild := artifactFSHooks.childOpen
	oldRegular := artifactFSHooks.regularOpen
	oldCopy := artifactFSHooks.copyStart
	artifactFSHooks.childOpen = childOpen
	artifactFSHooks.regularOpen = regularOpen
	artifactFSHooks.copyStart = copyStart
	artifactFSHooks.mu.Unlock()

	return func() {
		artifactFSHooks.mu.Lock()
		artifactFSHooks.childOpen = oldChild
		artifactFSHooks.regularOpen = oldRegular
		artifactFSHooks.copyStart = oldCopy
		artifactFSHooks.mu.Unlock()
	}
}

func artifactDirectoryCount(t *testing.T, base string) int {
	t.Helper()
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range entries {
		if validArtifactDirectoryName(entry.Name()) {
			count++
		}
	}
	return count
}

func waitForArtifactRemoval(t *testing.T, path string) {
	t.Helper()
	for attempt := 0; attempt < 100; attempt++ {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("artifact directory was not removed: %s", path)
}

func TestArtifactStagingRejectsLeafAndDirectorySymlinkSwaps(t *testing.T) {
	// Probe the actual filesystem, including Windows Developer Mode.
	probe := t.TempDir()
	if err := os.Symlink(probe, filepath.Join(probe, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	t.Run("leaf", func(t *testing.T) {
		root := t.TempDir()
		base := t.TempDir()
		output := writeArtifactOutput(t, root, map[string]string{"index.html": "safe"})
		outside := filepath.Join(t.TempDir(), "outside.txt")
		if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
		reset := setArtifactFSHooks(t, nil, func(name string) {
			if name != "index.html" {
				return
			}
			if err := os.Remove(filepath.Join(output, name)); err != nil {
				t.Error(err)
			}
			if err := os.Symlink(outside, filepath.Join(output, name)); err != nil {
				t.Error(err)
			}
		}, nil)
		defer reset()
		if _, err := StageStaticArtifact(root, output, base, ArtifactLimits{}); err == nil {
			t.Fatal("expected leaf symlink swap to be rejected")
		}
		if count := artifactDirectoryCount(t, base); count != 0 {
			t.Fatalf("failed stage left %d directories", count)
		}
	})

	t.Run("intermediate directory", func(t *testing.T) {
		root := t.TempDir()
		base := t.TempDir()
		output := writeArtifactOutput(t, root, map[string]string{"link/index.html": "safe"})
		outsideDirectory := t.TempDir()
		if err := os.WriteFile(filepath.Join(outsideDirectory, "index.html"), []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
		reset := setArtifactFSHooks(t, func(name string) {
			if name != "link" {
				return
			}
			if err := os.RemoveAll(filepath.Join(output, name)); err != nil {
				t.Error(err)
			}
			if err := os.Symlink(outsideDirectory, filepath.Join(output, name)); err != nil {
				t.Error(err)
			}
		}, nil, nil)
		defer reset()
		if _, err := StageStaticArtifact(root, output, base, ArtifactLimits{}); err == nil {
			t.Fatal("expected directory symlink swap to be rejected")
		}
		if count := artifactDirectoryCount(t, base); count != 0 {
			t.Fatalf("failed stage left %d directories", count)
		}
	})
}

func TestArtifactStagingRejectsGrowthBeyondRemainingQuota(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	current := stageArtifactFixture(t, root, base, "A", ArtifactLimits{MaxBytes: 1})
	store, err := NewStaticArtifactStore(base)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Activate(current); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(root, "dist")
	reset := setArtifactFSHooks(t, nil, nil, func(relativePath string) {
		if relativePath != "index.html" {
			return
		}
		file, err := os.OpenFile(filepath.Join(output, relativePath), os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		if _, err := file.WriteString("B"); err != nil {
			t.Error(err)
		}
	})
	defer reset()
	if _, err := StageStaticArtifact(root, output, base, ArtifactLimits{MaxBytes: 1}); err == nil {
		t.Fatal("expected growth beyond remaining quota to fail staging")
	}
	active, err := store.Current()
	if err != nil {
		t.Fatal(err)
	}
	if active == nil || active.ID != current.ID {
		t.Fatalf("old artifact changed: %+v", active)
	}
	if _, err := os.Stat(current.Root); err != nil {
		t.Fatalf("old artifact was removed: %v", err)
	}
	if count := artifactDirectoryCount(t, base); count != 1 {
		t.Fatalf("failed stage left %d directories", count)
	}
}

func TestArtifactStagingEnforcesTraversalQuotas(t *testing.T) {
	t.Run("deep empty tree", func(t *testing.T) {
		root := t.TempDir()
		base := t.TempDir()
		output := filepath.Join(root, "dist")
		path := output
		for depth := 0; depth <= maxArtifactDepth; depth++ {
			path = filepath.Join(path, fmt.Sprintf("d%02d", depth))
		}
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := StageStaticArtifact(root, output, base, ArtifactLimits{}); err == nil || !strings.Contains(err.Error(), "maximum directory depth") {
			t.Fatalf("depth error = %v", err)
		}
		if count := artifactDirectoryCount(t, base); count != 0 {
			t.Fatalf("failed stage left %d directories", count)
		}
	})

	t.Run("wide hidden empty-directory tree", func(t *testing.T) {
		root := t.TempDir()
		base := t.TempDir()
		output := filepath.Join(root, "dist")
		if err := os.MkdirAll(output, 0700); err != nil {
			t.Fatal(err)
		}
		for index := 0; index <= maxArtifactEntries; index++ {
			if err := os.Mkdir(filepath.Join(output, fmt.Sprintf(".skip-%06d", index)), 0700); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := StageStaticArtifact(root, output, base, ArtifactLimits{}); err == nil || !strings.Contains(err.Error(), "maximum directory entries") {
			t.Fatalf("entry quota error = %v", err)
		}
		if count := artifactDirectoryCount(t, base); count != 0 {
			t.Fatalf("failed stage left %d directories", count)
		}
	})
}

func TestArtifactBuildAndStagingCancellationPreserveCurrentArtifact(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	current := stageArtifactFixture(t, root, base, "OLD", ArtifactLimits{})
	store, err := NewStaticArtifactStore(base)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Activate(current); err != nil {
		t.Fatal(err)
	}

	t.Run("command", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		result := make(chan error, 1)
		go func() {
			_, err := BuildAndStageStaticArtifact(ctx, CommandConfig{
				Executable: os.Args[0],
				Args:       []string{"-test.run=^TestCommandChildProcess$"},
				WorkDir:    root,
				Env: map[string]string{
					"LOCALCLOUD_COMMAND_HELPER": "1",
					"LOCALCLOUD_TEST_SLEEP_MS":  "10000",
				},
				TimeoutSeconds: 600,
			}, root, filepath.Join(root, "dist"), base, ArtifactLimits{}, nil)
			result <- err
		}()
		time.Sleep(100 * time.Millisecond)
		cancel()
		select {
		case err := <-result:
			if err == nil {
				t.Fatal("expected canceled build")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("canceled build did not return")
		}
		if count := artifactDirectoryCount(t, base); count != 1 {
			t.Fatalf("canceled command left %d staged directories", count)
		}
	})

	t.Run("staging", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(root, "dist", "index.html"), []byte("NEW"), 0600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		reset := setArtifactFSHooks(t, nil, nil, func(string) { cancel() })
		defer reset()
		if _, err := StageStaticArtifactContext(ctx, root, filepath.Join(root, "dist"), base, ArtifactLimits{}); err == nil {
			t.Fatal("expected canceled staging")
		}
		if count := artifactDirectoryCount(t, base); count != 1 {
			t.Fatalf("canceled stage left %d directories", count)
		}
		active, err := store.Current()
		if err != nil {
			t.Fatal(err)
		}
		if active == nil || active.ID != current.ID {
			t.Fatalf("current artifact changed: %+v", active)
		}
	})
}

func TestArtifactStagingRejectsPortablePathCollisionsAndWindowsAliases(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	// Case-insensitive filesystems cannot hold both spellings in one directory.
	output := writeArtifactOutput(t, root, map[string]string{"A.txt": "upper"})
	if _, err := os.Stat(filepath.Join(output, "a.txt")); err == nil {
		artifact := stageArtifactFixture(t, root, base, "single", ArtifactLimits{})
		if err := artifact.origin.disposeStaged(); err != nil {
			t.Fatal(err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	} else {
		writeArtifactOutput(t, root, map[string]string{"a.txt": "lower"})
		if _, err := StageStaticArtifact(root, output, base, ArtifactLimits{}); err == nil || !strings.Contains(err.Error(), "duplicate static output path") {
			t.Fatalf("case collision error = %v", err)
		}
	}

	for _, name := range []string{"CON.txt", "file:stream"} {
		if err := validateArtifactRelativePath(name); err == nil {
			t.Fatalf("expected %q to be rejected", name)
		}
	}
}

func TestStaticArtifactStoreCleanupRemovesOnlyOwnedAbandonedArtifacts(t *testing.T) {
	base := t.TempDir()
	abandoned := filepath.Join(base, ".artifact-"+strings.Repeat("a", 64))
	if err := os.Mkdir(abandoned, 0700); err != nil {
		t.Fatal(err)
	}
	receipt, err := json.Marshal(artifactReceiptData{Owner: "localcloud", Version: 1, Token: "previous-process"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(abandoned, artifactReceiptName), append(receipt, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	validWithoutReceipt := filepath.Join(base, ".artifact-"+strings.Repeat("b", 64))
	if err := os.Mkdir(validWithoutReceipt, 0700); err != nil {
		t.Fatal(err)
	}
	unknownDirectory := filepath.Join(base, ".artifact-unknown")
	if err := os.Mkdir(unknownDirectory, 0700); err != nil {
		t.Fatal(err)
	}

	store, err := NewStaticArtifactStore(base)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := os.Stat(abandoned); !os.IsNotExist(err) {
		t.Fatalf("owned abandoned artifact was not removed, stat error = %v", err)
	}
	for _, path := range []string{validWithoutReceipt, unknownDirectory} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("unowned directory was removed: %v", err)
		}
	}
}
