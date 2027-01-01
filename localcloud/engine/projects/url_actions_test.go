package projects

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"localcloud/engine/core"
)

func TestURLActionWebhookDoesNotFollowRedirects(t *testing.T) {
	requests := make(chan string, 2)
	_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) != 1 || body["url"] != "https://api.example.com" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected webhook request: %v %v", body, err)
		}
		requests <- r.URL.Path
		w.Header().Set("Location", "/other")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	status, err := sendEndpointWebhook(context.Background(), "https://example.com/notify", "https://api.example.com", network, func() bool { return true })
	if status != "unknown" || err == nil || len(requests) != 1 || <-requests != "/notify" {
		t.Fatalf("redirect result: %s %v", status, err)
	}
}

func TestURLActionsSkipCompletedAndRejectStaleGeneration(t *testing.T) {
	storage := t.TempDir()
	ResetForTesting(storage)
	core.SetStorageDir(storage)
	t.Cleanup(core.ResetStorageDir)
	root := t.TempDir()
	file := filepath.Join(root, ".env")
	if err := os.WriteFile(file, []byte("API_URL=old\n"), 0600); err != nil {
		t.Fatal(err)
	}
	registry.mu.Lock()
	registry.projects["project"] = &Project{ProjectID: "project", RunID: "run", ConfigRevision: 2, EndpointGeneration: 3, PublicHealth: PublicBackendHealth{Status: "healthy", URL: "https://example.com"}, Config: ProjectConfig{AuthorizedRoots: []string{root}, URLActions: []URLAction{{ID: "env", Kind: "env", Path: file, Key: "API_URL"}, {ID: "bad", Kind: "env", Path: file, Key: "MISSING"}}}}
	registry.mu.Unlock()
	results, err := RunURLActions(context.Background(), "project", 2)
	if err != nil || len(results) != 2 || results[0].Status != "succeeded" || results[1].Status != "failed" {
		t.Fatalf("results=%+v %v", results, err)
	}
	if err := os.WriteFile(file, []byte("API_URL=user-edit\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RunURLActions(context.Background(), "project", 2); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(file)
	if string(got) != "API_URL=user-edit\n" {
		t.Fatal("completed action was replayed")
	}
	if _, err := RunURLActions(context.Background(), "project", 1); err == nil {
		t.Fatal("stale revision accepted")
	}
}

func TestURLActionReconcilesInterruptedEnvWriteBeforeRetry(t *testing.T) {
	storage := t.TempDir()
	ResetForTesting(storage)
	core.SetStorageDir(storage)
	t.Cleanup(core.ResetStorageDir)
	root := t.TempDir()
	file := filepath.Join(root, ".env")
	if err := os.WriteFile(file, []byte("API_URL=manual\n"), 0600); err != nil {
		t.Fatal(err)
	}
	action := URLAction{ID: "api", Kind: "env", Path: file, Key: "API_URL"}
	p := &Project{ProjectID: "p", RunID: "run", ConfigRevision: 1, EndpointGeneration: 2,
		PublicHealth: PublicBackendHealth{Status: "healthy", URL: "https://api.example.com"},
		Config:       ProjectConfig{AuthorizedRoots: []string{root}, URLActions: []URLAction{action}}}
	registry.mu.Lock()
	registry.projects[p.ProjectID] = p
	registry.mu.Unlock()
	dir := filepath.Join(storage, "url-actions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := urlActionRecordPath(dir, p, action.ID)
	for _, delivered := range []bool{true, false} {
		if err := writeURLActionRecord(path, []byte(`{"id":"api","status":"running"}`)); err != nil {
			t.Fatal(err)
		}
		results, err := RunURLActions(t.Context(), p.ProjectID, 1)
		if err != nil || len(results) != 1 || results[0].Status != "unknown" {
			t.Fatalf("interrupted edit was retried: %+v %v", results, err)
		}
		if err := ReconcileURLAction(p.ProjectID, action.ID, 1, 2, delivered); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(file)
		if err != nil || string(data) != "API_URL=manual\n" {
			t.Fatalf("reconciliation changed file: %q %v", data, err)
		}
		results, err = RunURLActions(t.Context(), p.ProjectID, 1)
		if err != nil || len(results) != 1 || results[0].Status != "succeeded" {
			t.Fatalf("could not resolve interrupted edit: %+v %v", results, err)
		}
		expected := "manual"
		if !delivered {
			expected = p.PublicHealth.URL
		}
		data, err = os.ReadFile(file)
		if err != nil || string(data) != "API_URL="+expected+"\n" {
			t.Fatalf("unexpected replay: %q %v", data, err)
		}
	}
}

func TestURLActionWebhookLostResponseDoesNotResend(t *testing.T) {
	for _, status := range []int{http.StatusNoContent, http.StatusServiceUnavailable, 0} {
		var calls atomic.Int32
		_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.Method != http.MethodPost || r.URL.Path != "/notify" || r.TLS.ServerName != "example.com" {
				t.Errorf("unexpected webhook target: %s %s %s", r.Method, r.URL.Path, r.TLS.ServerName)
			}
			if status == 0 {
				panic(http.ErrAbortHandler) // Connection lost after receiving the request.
			}
			w.WriteHeader(status)
		}))
		result, err := sendEndpointWebhook(t.Context(), "https://example.com/notify", "https://api.example.com", network, func() bool { return true })
		want := "unknown"
		if status == http.StatusNoContent {
			want = "succeeded"
		}
		if result != want || (err == nil) != (want == "succeeded") || calls.Load() != 1 {
			t.Fatalf("HTTP %d: %s, %v, %d requests", status, result, err, calls.Load())
		}
	}
}

func TestURLActionReconciliationRejectsReplacedEndpoint(t *testing.T) {
	storage := t.TempDir()
	ResetForTesting(storage)
	core.SetStorageDir(storage)
	t.Cleanup(core.ResetStorageDir)
	p := &Project{ProjectID: "p", RunID: "run", ConfigRevision: 1, EndpointGeneration: 2, PublicHealth: PublicBackendHealth{Status: "healthy", URL: "https://api.example.com"}, Config: ProjectConfig{URLActions: []URLAction{{ID: "hook", Kind: "webhook", Destination: "https://example.com/notify"}}}}
	registry.mu.Lock()
	registry.projects[p.ProjectID] = p
	registry.mu.Unlock()
	dir := filepath.Join(storage, "url-actions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := urlActionRecordPath(dir, p, "hook")
	if err := writeURLActionRecord(path, []byte(`{"id":"hook","status":"running"}`)); err != nil {
		t.Fatal(err)
	}
	if err := ReconcileURLAction("p", "hook", 1, 1, false); err == nil {
		t.Fatal("stale endpoint reconciliation accepted")
	}
	if err := ReconcileURLAction("p", "hook", 1, 2, true); err != nil {
		t.Fatal(err)
	}
	results, err := RunURLActions(context.Background(), "p", 1)
	if err != nil || len(results) != 1 || results[0].Status != "succeeded" {
		t.Fatalf("confirmed delivery not preserved: %+v, %v", results, err)
	}
}

func TestURLActionEnvExactKeyAndRoot(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, ".env")
	initial := "OTHER_API_URL=old\r\nAPI_URL=old\r\n# keep\r\n"
	if err := os.WriteFile(file, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	action := URLAction{Kind: "env", Path: file, Key: "API_URL"}
	if err := updateEndpointEnv([]string{root}, action, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil || string(got) != "OTHER_API_URL=old\r\nAPI_URL=https://example.com\r\n# keep\r\n" {
		t.Fatalf("updated %q %v", got, err)
	}
	if err := updateEndpointEnv([]string{t.TempDir()}, action, "https://example.org"); err == nil {
		t.Fatal("outside file accepted")
	}
	action.Key = "MISSING"
	if err := updateEndpointEnv([]string{root}, action, "https://example.org"); err == nil {
		t.Fatal("missing key was invented")
	}
}
