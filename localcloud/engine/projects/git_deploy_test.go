package projects

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"localcloud/engine/core"
)

func TestGitCloneRejectsCredentialsAndExistingFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for _, address := range []string{"https://user:secret@example.com/repo.git", "ext::unexpected", "file:///workspace"} {
		if err := CloneGitWorkspace(ctx, root, address, "main"); err == nil || !strings.Contains(err.Error(), "repository URL") {
			t.Fatalf("unsafe repository URL was not rejected: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "keep"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CloneGitWorkspace(ctx, root, "https://example.com/repo.git", "main"); err == nil || !strings.Contains(err.Error(), "empty folder") {
		t.Fatalf("existing checkout was not rejected before network access: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "keep"))
	if err != nil || string(data) != "original" {
		t.Fatalf("existing file changed: %q, %v", data, err)
	}
}

func TestGitDeploymentBackend(t *testing.T) {
	if os.Getenv("POORCLOUD_GIT_BACKEND") != "1" {
		return
	}
	if content, err := os.ReadFile("content.txt"); err != nil || strings.TrimSpace(string(content)) == "BACKEND_FAIL" {
		os.Exit(1)
	}
	TestApplicationHTTPHelper(t)
}

func TestGitDeploymentRetriesCheckedOutRevision(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	r04Reset(t)
	remote := t.TempDir()
	checkout := filepath.Join(t.TempDir(), "checkout")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	commit := func(content string) {
		t.Helper()
		r04WriteContent(t, remote, content)
		git(remote, "add", "content.txt")
		git(remote, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-m", content)
	}
	git(remote, "init", "-b", "main")
	commit("A")
	git(remote, "clone", "--branch", "main", remote, checkout)
	if err := os.WriteFile(filepath.Join(checkout, ".git", "info", "exclude"), []byte("/dist/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := r04StaticConfig(t, checkout, true)
	cfg.Services[0].DevCommand.Args = []string{"-test.run=^TestGitDeploymentBackend$"}
	cfg.Services[0].EnvBindings["POORCLOUD_GIT_BACKEND"] = "1"
	id := r04Register(t, cfg)
	r04Build(t, id, "static", 1)
	ctx := t.Context()
	preview, err := StartPreview(ctx, id, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	commit("FAIL")
	prepare := func() GitUpdate {
		t.Helper()
		review, err := PrepareGitDeployment(ctx, id, []string{"static"}, "main", "origin", 1)
		if err != nil {
			t.Fatal(err)
		}
		return review
	}
	first := prepare()
	if err := ApplyGitDeployment(ctx, first.ReviewID, ApplicationCallbacks{}); err == nil || !strings.Contains(err.Error(), "deployment of static failed") {
		t.Fatalf("first deployment: %v", err)
	}
	if got := r04Get(t, preview.URL, 200); got != "A" {
		t.Fatalf("failed deployment replaced previous build: %q", got)
	}
	retry := prepare()
	if retry.Current != first.Incoming || retry.Current != retry.Incoming {
		t.Fatalf("expected retry of checked-out revision: %+v", retry)
	}
	if err := ApplyGitDeployment(ctx, retry.ReviewID, ApplicationCallbacks{}); err == nil || !strings.Contains(err.Error(), "deployment of static failed") {
		t.Fatalf("retry did not run build: %v", err)
	}
	history, err := core.ListActivity("deployments", id)
	if err != nil || len(history) != 2 || history[0].OperationID != retry.ReviewID || history[0].Status != "failed" {
		t.Fatalf("retry missing from deployment history: %+v, %v", history, err)
	}
	if got := r04Get(t, preview.URL, 200); got != "A" {
		t.Fatalf("failed retry replaced previous build: %q", got)
	}
	if err := StopService(id, "backend"); err != nil {
		t.Fatal(err)
	}
	commit("B")
	if err := ApplyGitDeployment(ctx, prepare().ReviewID, ApplicationCallbacks{}); err == nil || !strings.Contains(err.Error(), "start the backend") {
		t.Fatalf("frontend-only deployment did not defer for an offline backend: %v", err)
	}
	if service := r04ServiceState(t, id, "backend"); service.Status != "stopped" {
		t.Fatalf("deployment started unselected backend: %+v", service)
	}
	if got := r04Get(t, preview.URL, 200); got != "A" {
		t.Fatalf("deferred deployment replaced previous build: %q", got)
	}
	if err := StartService(id, "backend", ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	commit("BACKEND_FAIL")
	coordinated, err := PrepareGitDeployment(ctx, id, []string{"static", "backend"}, "main", "origin", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyGitDeployment(ctx, coordinated.ReviewID, ApplicationCallbacks{}); err == nil || !strings.Contains(err.Error(), "deployment of backend failed") {
		t.Fatalf("backend failure did not stop coordinated deployment: %v", err)
	}
	if got := r04Get(t, preview.URL, 200); got != "A" {
		t.Fatalf("backend failure replaced previous frontend: %q", got)
	}
	if backend := r04ServiceState(t, id, "backend"); backend.Status != "failed" || backend.Error == "" {
		t.Fatalf("backend readiness failure looked like an intentional stop: %+v", backend)
	}
	commit("RECOVERED")
	coordinated, err = PrepareGitDeployment(ctx, id, []string{"static", "backend"}, "main", "origin", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyGitDeployment(ctx, coordinated.ReviewID, ApplicationCallbacks{}); err != nil {
		t.Fatalf("coordinated retry could not recover failed backend: %v", err)
	}
	if got := r04Get(t, preview.URL, 200); got != "RECOVERED" {
		t.Fatalf("retry did not replace frontend after backend recovery: %q", got)
	}
}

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
	if !strings.Contains(reviewed.ChangeSummary, "file") || !strings.Contains(reviewed.ChangeSummary, "1 file changed") {
		t.Fatalf("review omitted incoming changes: %q", reviewed.ChangeSummary)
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
	if err := os.WriteFile(filepath.Join(clone, ".git", "info", "exclude"), []byte("/settings.local\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clone, "settings.local"), []byte("operator settings"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remote, "settings.local"), []byte("incoming settings"), 0600); err != nil {
		t.Fatal(err)
	}
	git(remote, "add", "settings.local")
	git(remote, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-m", "Add settings")
	reviewed, err = PrepareGitDeployment(ctx, "shared", []string{"api", "web"}, "main", "origin", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyGitUpdate(ctx, reviewed); err == nil {
		t.Fatal("Git deployment overwrote ignored settings")
	}
	ignored, err := os.ReadFile(filepath.Join(clone, "settings.local"))
	if err != nil || string(ignored) != "operator settings" {
		t.Fatalf("ignored settings changed: %q, %v", ignored, err)
	}
	if err := os.Remove(filepath.Join(clone, "settings.local")); err != nil {
		t.Fatal(err)
	}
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
