package projects

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateServiceEnvironmentFileRootedNestedReview(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"DATABASE_URL": "saved-value"}
	if err := changeProject(projectID, func(p *Project) error { p.Config.Services[0] = service; return nil }); err != nil {
		t.Fatal(err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(service.RootDir, "nested")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".env.local")
	original := []byte("DATABASE_URL=old\nKEEP=yes\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, path, func(got, key string) bool {
		return got == path && key == "DATABASE_URL"
	})
	if err != nil || !updated {
		t.Fatalf("update=%t err=%v", updated, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, []byte("DATABASE_URL=saved-value\nKEEP=yes\n")) {
		t.Fatalf("nested result=%q err=%v", got, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != before.Mode().Perm() {
		t.Fatalf("mode=%v want=%v err=%v", info, before.Mode().Perm(), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != ".env.local" {
		t.Fatalf("temporary files remain: %v err=%v", entries, err)
	}
}

func TestReplaceReviewedEnvironmentFileRechecksBeforeReplacing(t *testing.T) {
	t.Run("file changed after review", func(t *testing.T) {
		dir := t.TempDir()
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "nested", ".env")
		original := []byte("DATABASE_URL=reviewed\n")
		changed := []byte("DATABASE_URL=external-change\n")
		if err := os.WriteFile(path, original, 0600); err != nil {
			t.Fatal(err)
		}
		before, err := readReviewedEnvironmentFile(root, filepath.Join("nested", ".env"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, changed, 0600); err != nil {
			t.Fatal(err)
		}
		if err := replaceReviewedEnvironmentFile(root, filepath.Join("nested", ".env"), before, []byte("DATABASE_URL=overwrite\n")); err == nil {
			t.Fatal("changed file was overwritten")
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, changed) {
			t.Fatalf("changed file=%q err=%v", got, err)
		}
		entries, err := os.ReadDir(filepath.Dir(path))
		if err != nil || len(entries) != 1 || entries[0].Name() != ".env" {
			t.Fatalf("temporary files remain: %v err=%v", entries, err)
		}
	})

	t.Run("parent replaced by file", func(t *testing.T) {
		dir := t.TempDir()
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		parent := filepath.Join(dir, "nested")
		if err := os.Mkdir(parent, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(parent, ".env")
		if err := os.WriteFile(path, []byte("DATABASE_URL=reviewed\n"), 0600); err != nil {
			t.Fatal(err)
		}
		before, err := readReviewedEnvironmentFile(root, filepath.Join("nested", ".env"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(parent); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(parent, []byte("not a directory"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := replaceReviewedEnvironmentFile(root, filepath.Join("nested", ".env"), before, []byte("DATABASE_URL=overwrite\n")); err == nil {
			t.Fatal("replacement accepted a regular-file parent")
		}
		got, err := os.ReadFile(parent)
		if err != nil || string(got) != "not a directory" {
			t.Fatalf("parent file=%q err=%v", got, err)
		}
	})

	t.Run("rejects traversal path", func(t *testing.T) {
		dir := t.TempDir()
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		if err := replaceReviewedEnvironmentFile(root, "nested/../.env", reviewedEnvironmentFile{}, []byte("x")); err == nil {
			t.Fatal("accepted traversal path")
		}
	})
}

func TestReviewedEnvironmentFileRejectsUnsafePathsAndLinks(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, path := range []string{"", ".", "../.env", "nested/../.env", filepath.Join(dir, ".env")} {
		if _, err := readReviewedEnvironmentFile(root, path); err == nil {
			t.Errorf("accepted malformed relative path %q", path)
		}
	}
	outside := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(outside, []byte("DATABASE_URL=old\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(dir, "linked")); err == nil {
		if _, err := readReviewedEnvironmentFile(root, filepath.Join("linked", ".env")); err == nil {
			t.Fatal("directory symlink accepted")
		}
	}
	large := filepath.Join(dir, ".env.large")
	if err := os.WriteFile(large, bytes.Repeat([]byte{'x'}, maxEnvironmentFileSize+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readReviewedEnvironmentFile(root, ".env.large"); err == nil {
		t.Fatal("oversized file accepted")
	}
}

func TestUpdateServiceEnvironmentFileRejectsOversizedReplacementWithoutWriting(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"DATABASE_URL": strings.Repeat("x", 4096)}
	if err := changeProject(projectID, func(p *Project) error { p.Config.Services[0] = service; return nil }); err != nil {
		t.Fatal(err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(service.RootDir, ".env")
	original := append([]byte("DATABASE_URL=old\n#"), bytes.Repeat([]byte{'x'}, maxEnvironmentFileSize-len("DATABASE_URL=old\n#"))...)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, path, func(string, string) bool { return true }); err == nil || updated {
		t.Fatalf("oversized replacement accepted: update=%t err=%v", updated, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("original changed: size=%d err=%v", len(got), err)
	}
}

func TestUpdateServiceEnvironmentFileRejectsDirectoryAndBadBasename(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"DATABASE_URL": "saved-value"}
	if err := changeProject(projectID, func(p *Project) error { p.Config.Services[0] = service; return nil }); err != nil {
		t.Fatal(err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(service.RootDir, ".env")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{directory, filepath.Join(service.RootDir, "config.txt")} {
		if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, path, func(string, string) bool { return true }); err == nil || updated {
			t.Errorf("accepted invalid selected file %q: update=%t err=%v", path, updated, err)
		}
	}
	info, err := os.Stat(directory)
	if err != nil || !info.IsDir() {
		t.Fatalf(".env directory changed: info=%v err=%v", info, err)
	}
}

func TestUpdateServiceEnvironmentFileRejectsStaleModeWithoutWrites(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"DATABASE_URL": "saved-value"}
	if err := changeProject(projectID, func(p *Project) error { p.Config.Services[0] = service; return nil }); err != nil {
		t.Fatal(err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(service.RootDir, "nested")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".env")
	original := []byte("DATABASE_URL=old\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, path, func(string, string) bool {
		if err := os.Chmod(path, 0400); err != nil {
			return false
		}
		t.Cleanup(func() {
			if err := os.Chmod(path, 0600); err != nil {
				t.Errorf("restore file permissions: %v", err)
			}
		})
		return true
	}); err == nil || updated {
		t.Fatalf("stale mode accepted: update=%t err=%v", updated, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("target changed: %q err=%v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != ".env" || strings.HasSuffix(entries[0].Name(), ".tmp") {
		t.Fatalf("unexpected directory entries: %v err=%v", entries, err)
	}
}
