//go:build !windows

package runtimes

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimeStagePreservesUnreadableMarkerAndRetries(t *testing.T) {
	root := t.TempDir()
	name := fmt.Sprintf(".stage-%s-1700000000000000000-012345abcdef", StaticCatalog[0].ID)
	dir := filepath.Join(root, name)
	makeStageFixture(t, dir, name, false)
	marker := filepath.Join(dir, runtimeStageMarker)
	if err := os.Chmod(marker, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(marker, 0600)
	if file, err := os.Open(marker); err == nil {
		file.Close()
		t.Skip("current privileges bypass marker read permissions")
	}

	manager, err := NewManager(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("stage not preserved after unreadable marker: %v", err)
	}
	if err := os.Chmod(marker, 0600); err != nil {
		t.Fatal(err)
	}
	manager.CleanIncompleteStages()
	assertManagerStageResult(t, root, dir, true)
}

func TestRuntimeStagePreservesNonWritableExtractionAndRetries(t *testing.T) {
	root := t.TempDir()
	name := fmt.Sprintf(".stage-%s-1700000000000000000-012345abcdef", StaticCatalog[0].ID)
	dir := filepath.Join(root, name)
	makeStageFixture(t, dir, name, false)
	extracted := filepath.Join(dir, "extracted")
	if err := os.Mkdir(extracted, 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(extracted, "sentinel")
	if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(extracted, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(extracted, 0700)
	probe := filepath.Join(extracted, "permission-probe")
	if err := os.WriteFile(probe, nil, 0600); err == nil {
		os.Remove(probe)
		t.Skip("current privileges bypass extraction write permissions")
	}

	manager, err := NewManager(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("sentinel not preserved after failed cleanup: %v", err)
	}
	if got, err := os.ReadFile(sentinel); err != nil || string(got) != "keep" {
		t.Fatalf("sentinel changed: %q, %v", got, err)
	}
	if err := os.Chmod(extracted, 0700); err != nil {
		t.Fatal(err)
	}
	manager.CleanIncompleteStages()
	assertManagerStageResult(t, root, dir, true)
}

func TestRuntimeStageCreationPreservesSiblingWhenRootIsNotWritable(t *testing.T) {
	root := t.TempDir()
	name := ".stage-existing-sibling"
	dir := filepath.Join(root, name)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(dir, "keep")
	if err := os.WriteFile(sentinel, []byte("sibling bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(root, 0700)
	probe := filepath.Join(root, "permission-probe")
	if err := os.WriteFile(probe, nil, 0600); err == nil {
		os.Remove(probe)
		t.Skip("current privileges bypass root write permissions")
	}

	if _, _, err := newRuntimeStage(root, StaticCatalog[0].ID); err == nil {
		t.Fatal("newRuntimeStage succeeded with non-writable storage root")
	}
	if got, err := os.ReadFile(sentinel); err != nil || string(got) != "sibling bytes" {
		t.Fatalf("existing sibling changed: %q, %v", got, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("unexpected root entries after failed creation: %v", entries)
	}
}

func TestRuntimeStageSweepPreservesRestrictedStageAndRetries(t *testing.T) {
	root := t.TempDir()
	name := fmt.Sprintf(".stage-%s-1700000000000000000-012345abcdef", StaticCatalog[0].ID)
	dir := filepath.Join(root, name)
	makeStageFixture(t, dir, name, false)
	if err := os.Chmod(dir, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("current privileges bypass stage read/search permissions")
	}

	manager, err := NewManager(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("restricted stage not preserved after sweep: %v", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	manager.CleanIncompleteStages()
	assertManagerStageResult(t, root, dir, true)
}
