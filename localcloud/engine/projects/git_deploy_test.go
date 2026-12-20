package projects

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestGitDeploymentRequiresReviewedFastForward(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	remote := t.TempDir()
	clone := filepath.Join(t.TempDir(), "checkout")
	git := func(dir string, args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		if data, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, data)
		}
	}
	commit := func(dir, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "file"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		git(dir, "add", "file")
		git(dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-m", text)
	}
	git(remote, "init", "-b", "main")
	commit(remote, "first")
	git(remote, "clone", "--branch", "main", remote, clone)
	commit(remote, "second")
	ctx := context.Background()
	ResetForTesting(t.TempDir())
	registry.mu.Lock()
	registry.projects["shared"] = &Project{ProjectID: "shared", ConfigRevision: 1, Config: ProjectConfig{
		AuthorizedRoots: []string{clone},
		Services:        []ServiceConfig{{ServiceID: "web", Role: ServiceRoleFrontend, RootDir: clone}, {ServiceID: "api", Role: ServiceRoleBackend, RootDir: clone}},
	}}
	registry.mu.Unlock()
	reviewed, err := PrepareGitDeployment(ctx, "shared", []string{"web", "api"}, "main", "origin", 1)
	if err != nil {
		t.Fatal(err)
	}
	if reviewed.Current == reviewed.Incoming {
		t.Fatal("incoming commit missing")
	}
	if len(reviewed.ServiceIDs) != 2 || reviewed.ServiceIDs[0] != "api" || reviewed.ServiceIDs[1] != "web" {
		t.Fatalf("unexpected deployment order: %v", reviewed.ServiceIDs)
	}
	if _, err := PrepareGitDeployment(ctx, "shared", []string{"api", "api"}, "main", "origin", 1); err == nil {
		t.Fatal("duplicate service selection accepted")
	}
	if err := os.WriteFile(filepath.Join(clone, "file"), []byte("dirty"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := applyGitUpdate(ctx, reviewed); err == nil {
		t.Fatal("dirty checkout accepted")
	}
	git(clone, "restore", "file")
	if err := applyGitUpdate(ctx, reviewed); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(clone, "file"))
	if err != nil || string(data) != "second" {
		t.Fatalf("checkout=%q %v", data, err)
	}
	if err := applyGitUpdate(ctx, reviewed); err == nil {
		t.Fatal("stale approval accepted")
	}
	commit(clone, "local-only")
	commit(remote, "remote-only")
	if _, err := prepareGitUpdate(ctx, clone, "main", "origin"); err == nil {
		t.Fatal("divergent branch accepted")
	}
	data, err = os.ReadFile(filepath.Join(clone, "file"))
	if err != nil || string(data) != "local-only" {
		t.Fatalf("divergent review changed worktree: %q %v", data, err)
	}
}
