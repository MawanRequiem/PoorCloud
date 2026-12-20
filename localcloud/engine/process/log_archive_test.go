package process

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLogArchiveFailureKeepsSessionLogs(t *testing.T) {
	ResetLogStoreForTesting()
	path := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var failures int
	EnableLogArchive(path, func(error) { failures++ })
	t.Cleanup(func() {
		EnableLogArchive("", nil)
		ResetLogStoreForTesting()
	})
	AppendServiceLogs("project", "service", "run", []string{"first"})
	AppendServiceLogs("project", "service", "run", []string{"second"})
	got := ReplayLogs("project", "service", true)
	if len(got) != 2 || got[0].Text != "first" || got[1].Text != "second" || failures != 1 {
		t.Fatalf("session fallback: %+v; warnings: %d", got, failures)
	}
}

func TestLogArchiveRetainsExactSourceAcrossSessions(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	archive := logArchive{dir: dir}
	if err := archive.append("project", []LogLineEntry{
		{Seq: 1, Timestamp: now.UnixMilli(), ServiceID: "backend", RunID: "run-b", Text: "backend output"},
		{Seq: 2, Timestamp: now.UnixMilli(), ServiceID: "frontend", RunID: "run-f", Text: "frontend output"},
	}, now); err != nil {
		t.Fatal(err)
	}
	reopened := logArchive{dir: dir}
	entries, err := reopened.read("project", "frontend", true, now)
	if err != nil || len(entries) != 1 || entries[0].Seq != 2 || entries[0].RunID != "run-f" || entries[0].Text != "frontend output" {
		t.Fatalf("source replay: %+v, %v", entries, err)
	}
	entries, err = reopened.read("project", "frontend", true, now.AddDate(0, 0, 8))
	if err != nil || len(entries) != 0 {
		t.Fatalf("expired replay: %+v, %v", entries, err)
	}
}
