package runtimes

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestNewManagerPreservesUnmarkedStageDirectories(t *testing.T) {
	validName := fmt.Sprintf(".stage-%s-1700000000000000000-012345abcdef", StaticCatalog[0].ID)
	malformedName := ".stage-" + StaticCatalog[0].ID + "-malformed"
	unknownName := ".stage-unknown-runtime-1700000000000000000-012345abcdef"

	for _, tc := range []struct {
		name, marker string
		removed      bool
	}{
		{name: ".stage-personal"},
		{name: validName},
		{name: malformedName, marker: malformedName},
		{name: ".stage-" + StaticCatalog[0].ID + "-999999999999999999999-012345abcdef", marker: ".stage-" + StaticCatalog[0].ID + "-999999999999999999999-012345abcdef"},
		{name: ".stage-" + StaticCatalog[0].ID + "-1700000000000000000-012345abcdeg", marker: ".stage-" + StaticCatalog[0].ID + "-1700000000000000000-012345abcdeg"},
		{name: validName, marker: validName + "x"},
		{name: validName, marker: validName[:len(validName)-1] + "g"},
		{name: validName, marker: unknownName},
		{name: unknownName, marker: unknownName},
		{name: validName, marker: validName, removed: true},
	} {
		t.Run(tc.name+" marker="+tc.marker, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, tc.name)
			makeStageFixture(t, dir, tc.marker, false)
			if tc.removed {
				probe := filepath.Join(dir, "extracted", "bin", "probe")
				if err := os.MkdirAll(filepath.Dir(probe), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(probe, []byte("partial extraction"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			assertManagerStageResult(t, root, dir, tc.removed)
		})
	}
}

func TestNewManagerPreservesStageWithUnexpectedSibling(t *testing.T) {
	name := fmt.Sprintf(".stage-%s-1700000000000000000-012345abcdef", StaticCatalog[0].ID)
	root := t.TempDir()
	dir := filepath.Join(root, name)
	makeStageFixture(t, dir, name, false)
	personalData := filepath.Join(dir, "personal-data")
	if err := os.WriteFile(personalData, []byte("keep personal data"), 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := NewManager(root); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(personalData); err != nil || string(got) != "keep personal data" {
		t.Errorf("unexpected sibling changed: %q, %v", got, err)
	}
}

func TestNewManagerPreservesStageFilesAndLinks(t *testing.T) {
	name := fmt.Sprintf(".stage-%s-1700000000000000000-012345abcdef", StaticCatalog[0].ID)
	for _, kind := range []string{"file", "symlink directory", "symlink marker", "marker directory"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, name)
			switch kind {
			case "file":
				if err := os.WriteFile(dir, []byte("stage file"), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink directory":
				target := t.TempDir()
				if err := os.WriteFile(filepath.Join(target, "outside-payload"), []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, dir); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
				if _, err := NewManager(root); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Lstat(dir); err != nil {
					t.Errorf("stage link was removed: %v", err)
				}
				if got, err := os.ReadFile(filepath.Join(target, "outside-payload")); err != nil || string(got) != "keep" {
					t.Errorf("outside target changed: %q, %v", got, err)
				}
				return
			default:
				marker := ""
				if kind == "symlink marker" || kind == "marker directory" {
					marker = name
				}
				makeStageFixture(t, dir, marker, kind == "marker directory")
				if kind == "symlink marker" {
					markerPath := filepath.Join(dir, runtimeStageMarker)
					if err := os.Remove(markerPath); err != nil {
						t.Fatal(err)
					}
					target := filepath.Join(root, "marker-target")
					if err := os.WriteFile(target, []byte(name), 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(target, markerPath); err != nil {
						t.Skipf("symlinks unavailable: %v", err)
					}
				}
			}
			if kind == "file" {
				if _, err := NewManager(root); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(dir); err != nil {
					t.Errorf("stage file was removed: %v", err)
				}
				return
			}
			assertManagerStageResult(t, root, dir, false)
		})
	}
}

func TestRuntimeStageCleanupPreservesReplacement(t *testing.T) {
	root := t.TempDir()
	stage, cleanup, err := newRuntimeStage(root, StaticCatalog[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(stage)
	if err := os.WriteFile(filepath.Join(stage, "archive.download"), []byte("owned"), 0600); err != nil {
		t.Fatal(err)
	}

	cleanRuntimeStages(root)
	if _, err := os.Stat(filepath.Join(stage, runtimeStageMarker)); err != nil {
		t.Errorf("active marker did not survive cleanup: %v", err)
	}

	moved := filepath.Join(root, name+"-moved")
	if err := os.Rename(stage, moved); err != nil {
		cleanup()
		if _, statErr := os.Stat(stage); !os.IsNotExist(statErr) {
			t.Errorf("cleanup left stage after rename refusal: %v", statErr)
		}
		return
	}
	if err := os.Mkdir(stage, 0700); err != nil {
		cleanup()
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "replacement"), []byte("keep"), 0600); err != nil {
		cleanup()
		t.Fatal(err)
	}
	cleanup()
	if got, err := os.ReadFile(filepath.Join(stage, "replacement")); err != nil || string(got) != "keep" {
		t.Errorf("cleanup changed replacement: %q, %v", got, err)
	}
}

func makeStageFixture(t *testing.T, dir, marker string, markerDirectory bool) {
	t.Helper()
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "archive.download"), []byte("partial install"), 0600); err != nil {
		t.Fatal(err)
	}
	if marker == "" {
		return
	}
	markerPath := filepath.Join(dir, runtimeStageMarker)
	if markerDirectory {
		if err := os.Mkdir(markerPath, 0700); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(markerPath, []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
}

func assertManagerStageResult(t *testing.T, root, dir string, removed bool) {
	t.Helper()
	if _, err := NewManager(root); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stat(dir)
	if removed {
		if !os.IsNotExist(err) {
			t.Errorf("stage directory remains, stat error: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("stage directory was not preserved: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "archive.download"))
	if err != nil {
		t.Errorf("payload was not preserved: %v", err)
	} else if string(got) != "partial install" {
		t.Errorf("payload changed: %q", got)
	}
}
