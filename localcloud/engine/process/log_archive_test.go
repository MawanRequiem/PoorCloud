package process

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"localcloud/engine/core"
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

func TestLogArchiveRepairsInterruptedAppendAndRotates(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	a := logArchive{dir: dir}
	write := func(seq int64, at time.Time) {
		t.Helper()
		if err := a.append("project", []LogLineEntry{{Seq: seq, Timestamp: at.UnixMilli(), Text: "output"}}, at); err != nil {
			t.Fatal(err)
		}
	}
	write(1, now)
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("first segment: %v, %v", files, err)
	}
	file, err := os.OpenFile(filepath.Join(dir, files[0].Name()), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString(`{"seq":`)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		t.Fatalf("inject interrupted write: %v, %v", err, closeErr)
	}
	write(2, now)
	write(3, now.AddDate(0, 0, 1))
	got, err := a.read("project", "", false, now.AddDate(0, 0, 1))
	if err != nil || len(got) != 3 || got[0].Seq != 1 || got[1].Seq != 2 || got[2].Seq != 3 {
		t.Fatalf("archived records: %+v, %v", got, err)
	}
	files, err = os.ReadDir(dir)
	if err != nil || len(files) != 2 {
		t.Fatalf("rotated segments: %v, %v", files, err)
	}
}

func TestLogArchiveAppliesConfiguredAge(t *testing.T) {
	now := time.Now()
	archive := logArchive{dir: t.TempDir(), retention: core.LogRetention{Days: 1, ProjectMB: 10, TotalMB: 20}}
	at := now.Add(-48 * time.Hour)
	if err := archive.append("project", []LogLineEntry{{Seq: 1, Timestamp: at.UnixMilli(), Text: "expired"}}, at); err != nil {
		t.Fatal(err)
	}
	if err := archive.append("project", []LogLineEntry{{Seq: 2, Timestamp: now.UnixMilli(), Text: "retained"}}, now); err != nil {
		t.Fatal(err)
	}
	got, err := archive.read("project", "", false, now)
	if err != nil || len(got) != 1 || got[0].Text != "retained" {
		t.Fatalf("retention: %+v, %v", got, err)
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
