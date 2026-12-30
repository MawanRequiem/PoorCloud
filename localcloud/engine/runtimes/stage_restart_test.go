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
	t.Run("mixed contents", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, name)
		makeStageFixture(t, dir, name, false)
		contents := map[string]string{
			"archive.download": "partial install",
			filepath.Join("extracted", "nested", "payload"): "extracted bytes",
			runtimeStageMarker: name,
			"personal-data":    "keep personal data",
		}
		for path, data := range contents {
			fullPath := filepath.Join(dir, path)
			if err := os.MkdirAll(filepath.Dir(fullPath), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(fullPath, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := NewManager(root); err != nil {
			t.Fatal(err)
		}
		for path, want := range contents {
			got, err := os.ReadFile(filepath.Join(dir, path))
			if err != nil || string(got) != want {
				t.Errorf("%s changed: %q, %v", path, got, err)
			}
		}
	})

	for _, kind := range []string{"archive.download directory", "extracted regular file"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, name)
			makeStageFixture(t, dir, name, false)
			if kind == "archive.download directory" {
				archive := filepath.Join(dir, "archive.download")
				if err := os.Remove(archive); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(archive, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(archive, "unexpected"), []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				extracted := filepath.Join(dir, "extracted")
				if err := os.WriteFile(extracted, []byte("unexpected extracted file"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := NewManager(root); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(dir); err != nil {
				t.Fatalf("invalid stage layout was removed: %v", err)
			}
			archive := filepath.Join(dir, "archive.download")
			if kind == "archive.download directory" {
				if got, err := os.ReadFile(filepath.Join(archive, "unexpected")); err != nil || string(got) != "keep" {
					t.Errorf("unexpected archive contents changed: %q, %v", got, err)
				}
			} else if got, err := os.ReadFile(archive); err != nil || string(got) != "partial install" {
				t.Errorf("original archive changed: %q, %v", got, err)
			}
		})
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

func TestRuntimeStageCleanupRefusesChangedMarker(t *testing.T) {
	for _, kind := range []string{"tampered contents", "replacement inode", "removed marker"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			stage, cleanup, err := newRuntimeStage(root, StaticCatalog[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			archive := filepath.Join(stage, "archive.download")
			if err := os.WriteFile(archive, []byte("owned payload"), 0600); err != nil {
				cleanup()
				t.Fatal(err)
			}
			marker := filepath.Join(stage, runtimeStageMarker)
			markerBytes, err := os.ReadFile(marker)
			if err != nil {
				cleanup()
				t.Fatal(err)
			}

			wantMarker := string(markerBytes)
			switch kind {
			case "tampered contents":
				changed := append([]byte(nil), markerBytes...)
				changed[0] ^= 1
				wantMarker = string(changed)
				if err := os.WriteFile(marker, changed, 0600); err != nil {
					cleanup()
					t.Fatal(err)
				}
			case "replacement inode":
				oldMarker := filepath.Join(root, "old-marker")
				if err := os.Rename(marker, oldMarker); err != nil {
					cleanup()
					if _, statErr := os.Stat(stage); !os.IsNotExist(statErr) {
						t.Errorf("cleanup did not remove owned stage after rename refusal: %v", statErr)
					}
					return
				}
				if err := os.WriteFile(marker, markerBytes, 0600); err != nil {
					cleanup()
					t.Fatal(err)
				}
			case "removed marker":
				if err := os.Remove(marker); err != nil {
					cleanup()
					if _, statErr := os.Stat(stage); !os.IsNotExist(statErr) {
						t.Errorf("cleanup did not remove owned stage after marker deletion refusal: %v", statErr)
					}
					return
				}
				wantMarker = ""
			}

			cleanup()
			if got, err := os.ReadFile(archive); err != nil || string(got) != "owned payload" {
				t.Errorf("cleanup changed payload: %q, %v", got, err)
			}
			if wantMarker == "" {
				if _, err := os.Lstat(marker); !os.IsNotExist(err) {
					t.Errorf("removed marker reappeared: %v", err)
				}
			} else if got, err := os.ReadFile(marker); err != nil || string(got) != wantMarker {
				t.Errorf("cleanup changed marker: %q, %v", got, err)
			}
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
