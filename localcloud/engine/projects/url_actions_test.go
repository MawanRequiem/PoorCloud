package projects

import (
	"context"

	"localcloud/engine/core"
	"os"
	"path/filepath"
	"testing"
)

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
