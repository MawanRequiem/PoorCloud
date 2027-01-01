package process

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStageStaticArtifactCopiesSafeOutputAndSkipsPrivateFiles(t *testing.T) {
	root := t.TempDir()
	out := filepath.Join(root, "dist")
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(out, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"index.html":        "<!doctype html><script src=\"app.js\"></script>",
		"app.js":            "console.log('ok')",
		".env":              "SECRET=do-not-publish",
		".git/config":       "private",
		"nested/config.key": "private",
	}
	for name, contents := range files {
		path := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}

	artifact, err := StageStaticArtifact(root, out, base, ArtifactLimits{})
	if err != nil {
		t.Fatalf("StageStaticArtifact failed: %v", err)
	}
	if artifact.ID == "" || artifact.TotalSize <= 0 || len(artifact.Files) != 2 {
		t.Fatalf("unexpected artifact metadata: %+v", artifact)
	}
	if _, err := os.Stat(filepath.Join(artifact.Root, "index.html")); err != nil {
		t.Fatalf("staged index missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(artifact.Root, ".env")); !os.IsNotExist(err) {
		t.Fatalf("private .env was staged, stat error = %v", err)
	}
}

func TestStageStaticArtifactRejectsSymlinkAndLimits(t *testing.T) {
	root := t.TempDir()
	out := filepath.Join(root, "dist")
	base := t.TempDir()
	if err := os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(out, "escape.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := StageStaticArtifact(root, out, base, ArtifactLimits{}); err == nil {
		t.Fatal("expected symlink output to be rejected")
	}

	_ = os.Remove(filepath.Join(out, "escape.txt"))
	if err := os.WriteFile(filepath.Join(out, "app.js"), []byte("app"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := StageStaticArtifact(root, out, base, ArtifactLimits{MaxFiles: 1}); err == nil {
		t.Fatal("expected file-count limit to be enforced")
	}
	if _, err := StageStaticArtifact(root, out, base, ArtifactLimits{MaxFileSize: 1}); err == nil {
		t.Fatal("expected file-size limit to be enforced")
	}
	if _, err := StageStaticArtifact(root, root, base, ArtifactLimits{}); err == nil {
		t.Fatal("expected project root to be rejected as static output")
	}
}

func TestStaticArtifactStorePreservesActiveArtifactAndRoutesSPA(t *testing.T) {
	root := t.TempDir()
	out := filepath.Join(root, "dist")
	base := t.TempDir()
	if err := os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), []byte("INDEX"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "app.js"), []byte("APP"), 0600); err != nil {
		t.Fatal(err)
	}
	artifact, err := StageStaticArtifact(root, out, base, ArtifactLimits{})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStaticArtifactStore(base)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Activate(artifact); err != nil {
		t.Fatal(err)
	}
	handler := store.Handler(true)

	request := func(method, path, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	if response := request(http.MethodGet, "/app.js", ""); response.Code != http.StatusOK || response.Body.String() != "APP" {
		t.Fatalf("asset response = %d %q", response.Code, response.Body.String())
	}
	if response := request(http.MethodGet, "/dashboard", "text/html"); response.Code != http.StatusOK || response.Body.String() != "INDEX" {
		t.Fatalf("SPA response = %d %q", response.Code, response.Body.String())
	}
	for _, path := range []string{"/missing.js", "/api/health", "/../index.html", "/.env"} {
		if response := request(http.MethodGet, path, "text/html"); response.Code != http.StatusNotFound || strings.Contains(response.Body.String(), "INDEX") {
			t.Fatalf("path %s unexpectedly served SPA: %d %q", path, response.Code, response.Body.String())
		}
	}
	if response := request(http.MethodPost, "/app.js", ""); response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", response.Code)
	}
}

func TestStaticArtifactStoreRejectsForgedAndCrossStoreArtifacts(t *testing.T) {
	root := t.TempDir()
	out := filepath.Join(root, "dist")
	base := t.TempDir()
	if err := os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), []byte("INDEX"), 0600); err != nil {
		t.Fatal(err)
	}
	artifact, err := StageStaticArtifact(root, out, base, ArtifactLimits{})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStaticArtifactStore(base)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	forged := *artifact
	forged.origin = nil
	if err := store.Activate(&forged); err == nil {
		t.Fatal("expected forged artifact to be rejected")
	}
	otherBase := t.TempDir()
	otherRoot := t.TempDir()
	otherOut := filepath.Join(otherRoot, "dist")
	if err := os.MkdirAll(otherOut, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherOut, "index.html"), []byte("OTHER"), 0600); err != nil {
		t.Fatal(err)
	}
	otherArtifact, err := StageStaticArtifact(otherRoot, otherOut, otherBase, ArtifactLimits{})
	if err != nil {
		t.Fatal(err)
	}
	otherStore, err := NewStaticArtifactStore(otherBase)
	if err != nil {
		t.Fatal(err)
	}
	defer otherStore.Close()
	if err := store.Activate(otherArtifact); err == nil {
		t.Fatal("expected cross-store activation to be rejected")
	}
	if err := store.Activate(artifact); err != nil {
		t.Fatal(err)
	}

	modified := *artifact
	modified.Files[0].Path = "tampered.html"
	if err := store.Activate(&modified); err == nil {
		t.Fatal("expected modified artifact metadata to be rejected")
	}
	current, err := store.Current()
	if err != nil {
		t.Fatal(err)
	}
	if current == nil || current.ID != artifact.ID || current.Files[0].Path != "index.html" {
		t.Fatalf("active artifact changed: %+v", current)
	}
}

func TestStaticArtifactStoreDiscardsStagedArtifact(t *testing.T) {
	root := t.TempDir()
	out := filepath.Join(root, "dist")
	base := t.TempDir()
	if err := os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), []byte("INDEX"), 0600); err != nil {
		t.Fatal(err)
	}
	artifact, err := StageStaticArtifact(root, out, base, ArtifactLimits{})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStaticArtifactStore(base)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Discard(artifact); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(artifact.Root); !os.IsNotExist(err) {
		t.Fatalf("staged directory still exists, stat error = %v", err)
	}
	if err := store.Discard(artifact); err != nil {
		t.Fatalf("second discard was not harmless: %v", err)
	}
}
