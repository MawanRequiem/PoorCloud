package process

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestArtifactActivationIsIdempotentAndDeduplicatesIdenticalContent(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	first := stageArtifactFixture(t, root, base, "IDENTICAL", ArtifactLimits{})
	store, err := NewStaticArtifactStore(base)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Activate(first); err != nil {
		t.Fatal(err)
	}
	if err := store.Activate(first); err != nil {
		t.Fatalf("identical activation was not idempotent: %v", err)
	}

	second := stageArtifactFixture(t, root, base, "IDENTICAL", ArtifactLimits{})
	if second.ID != first.ID {
		t.Fatalf("identical content produced different IDs: %q and %q", first.ID, second.ID)
	}
	if err := store.Activate(second); err != nil {
		t.Fatal(err)
	}
	current, err := store.Current()
	if err != nil {
		t.Fatal(err)
	}
	if current == nil || current.ID != first.ID || current.Root != first.Root {
		t.Fatalf("deduplication changed current artifact: %+v", current)
	}
	if _, err := os.Stat(first.Root); err != nil {
		t.Fatalf("active artifact was removed: %v", err)
	}
	if _, err := os.Stat(second.Root); !os.IsNotExist(err) {
		t.Fatalf("unused duplicate was not removed, stat error = %v", err)
	}
}

func TestArtifactLeaseKeepsRetiredSnapshotAliveUntilResponseCompletes(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	first := stageArtifactFixture(t, root, base, "FIRST", ArtifactLimits{})
	second := stageArtifactFixture(t, root, base, "SECOND", ArtifactLimits{})
	store, err := NewStaticArtifactStore(base)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Activate(first); err != nil {
		t.Fatal(err)
	}

	blocked := make(chan struct{})
	unblock := make(chan struct{})
	reset := setArtifactFSHooks(t, nil, func(name string) {
		if name != "index.html" {
			return
		}
		close(blocked)
		<-unblock
	}, nil)
	responseDone := make(chan *httptest.ResponseRecorder, 1)
	handler := store.Handler(true)
	go func() {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		responseDone <- response
	}()
	<-blocked
	if err := store.Activate(second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first.Root); err != nil {
		t.Fatalf("retired artifact was removed while leased: %v", err)
	}
	close(unblock)
	reset()

	var response *httptest.ResponseRecorder
	select {
	case response = <-responseDone:
	case <-time.After(5 * time.Second):
		t.Fatal("leased response did not complete")
	}
	if response.Code != http.StatusOK || response.Body.String() != "FIRST" {
		t.Fatalf("leased response = %d %q", response.Code, response.Body.String())
	}
	waitForArtifactRemoval(t, first.Root)

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	replacementResponse := httptest.NewRecorder()
	handler.ServeHTTP(replacementResponse, request)
	if replacementResponse.Code != http.StatusOK || replacementResponse.Body.String() != "SECOND" {
		t.Fatalf("replacement response = %d %q", replacementResponse.Code, replacementResponse.Body.String())
	}
}

func TestArtifactHTTPRules(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	output := writeArtifactOutput(t, root, map[string]string{
		"index.html":      "INDEX",
		"docs/index.html": "DOCS",
		"app.js":          "APPDATA",
	})
	artifact, err := StageStaticArtifact(root, output, base, ArtifactLimits{})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStaticArtifactStore(base)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Activate(artifact); err != nil {
		t.Fatal(err)
	}
	handler := store.HandlerWithAPIPrefix(true, "/backend-api")

	request := func(method, path, accept string, headers map[string]string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, nil)
		if accept != "" {
			request.Header.Set("Accept", accept)
		}
		for key, value := range headers {
			request.Header.Set(key, value)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	if response := request(http.MethodGet, "/", "", nil); response.Code != http.StatusOK || response.Body.String() != "INDEX" {
		t.Fatalf("root response = %d %q", response.Code, response.Body.String())
	}
	for _, path := range []string{"/docs", "/docs/"} {
		if response := request(http.MethodGet, path, "", nil); response.Code != http.StatusOK || response.Body.String() != "DOCS" {
			t.Fatalf("directory index %s = %d %q", path, response.Code, response.Body.String())
		}
	}
	if response := request(http.MethodGet, "/dashboard", "text/html", nil); response.Code != http.StatusOK || response.Body.String() != "INDEX" {
		t.Fatalf("SPA navigation = %d %q", response.Code, response.Body.String())
	}
	for name, accept := range map[string]string{
		"q-zero":        "text/html;q=0",
		"non-html":      "*/*",
		"json":          "application/json",
		"missing-js":    "*/*",
		"api":           "text/html",
		"custom-api":    "text/html",
		"asset":         "text/html",
		"static":        "text/html",
		"private":       "text/html",
		"encoded-dot":   "text/html",
		"encoded-slash": "text/html",
	} {
		path := "/dashboard"
		switch name {
		case "missing-js":
			path = "/missing.js"
		case "api":
			path = "/api/health"
		case "custom-api":
			path = "/backend-api/health"
		case "asset":
			path = "/assets/missing.css"
		case "static":
			path = "/static/missing.png"
		case "private":
			path = "/private/data"
		case "encoded-dot":
			path = "/%2e%2e/index.html"
		case "encoded-slash":
			path = "/assets%2fsecret"
		}
		if response := request(http.MethodGet, path, accept, nil); response.Code != http.StatusNotFound || response.Body.String() == "INDEX" {
			t.Fatalf("%s response = %d %q", name, response.Code, response.Body.String())
		}
	}
	if response := request(http.MethodPost, "/app.js", "", nil); response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("method response = %d %q", response.Code, response.Header().Get("Allow"))
	}

	head := request(http.MethodHead, "/app.js", "", nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("HEAD response = %d body=%d headers=%v", head.Code, head.Body.Len(), head.Header())
	}
	etag := head.Header().Get("ETag")
	if etag != `"`+artifact.ID+`"` || head.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("headers = %v", head.Header())
	}
	if response := request(http.MethodGet, "/app.js", "", map[string]string{"If-None-Match": etag}); response.Code != http.StatusNotModified {
		t.Fatalf("ETag revalidation = %d", response.Code)
	}
	rangeResponse := request(http.MethodGet, "/app.js", "", map[string]string{"Range": "bytes=0-1"})
	if rangeResponse.Code != http.StatusPartialContent || rangeResponse.Body.String() != "AP" {
		t.Fatalf("range response = %d %q", rangeResponse.Code, rangeResponse.Body.String())
	}
}

func TestCacheReplacementAfterStopRetainsOnlyLatestAndLeasedBuilds(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	build := func(body string) (*StaticArtifactStore, *StaticArtifact) {
		t.Helper()
		store, err := NewStaticArtifactStore(base)
		if err != nil {
			t.Fatal(err)
		}
		artifact := stageArtifactFixture(t, root, base, body, ArtifactLimits{})
		if err := CacheStaticArtifact(artifact); err != nil {
			t.Fatal(err)
		}
		if err := store.Activate(artifact); err != nil {
			t.Fatal(err)
		}
		return store, artifact
	}
	first, original := build("first")
	lease, err := first.Acquire(original.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, previous := build("second")
	file, _, err := lease.Open("index.html")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	lease.Release()
	waitForArtifactRemoval(t, original.Root)
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	third, current := build("third")
	if err := third.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(previous.Root); !os.IsNotExist(err) {
		t.Fatalf("superseded build remains after stop: %v", err)
	}
	restored, err := RestoreStaticArtifact(base, current.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := restored.origin.disposeStaged(); err != nil {
		t.Fatal(err)
	}
}

func TestArtifactStoreCloseWaitsForLeaseAndIsRepeatable(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	artifact := stageArtifactFixture(t, root, base, "ACTIVE", ArtifactLimits{})
	store, err := NewStaticArtifactStore(base)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Activate(artifact); err != nil {
		t.Fatal(err)
	}
	lease, err := store.Acquire(artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("repeat close failed: %v", err)
	}
	if _, err := os.Stat(artifact.Root); err != nil {
		t.Fatalf("leased artifact was removed on close: %v", err)
	}
	lease.Release()
	lease.Release()
	waitForArtifactRemoval(t, artifact.Root)
	if _, err := store.Acquire(artifact.ID); err == nil {
		t.Fatal("expected closed store acquisition to fail")
	}
}
