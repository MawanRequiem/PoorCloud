package process

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"localcloud/engine/core"
)

func TestLogArchivePrunesInactiveProjectsOnStartupAndSettingsSave(t *testing.T) {
	for _, trigger := range []string{"startup", "save"} {
		t.Run(trigger, func(t *testing.T) {
			dir := t.TempDir()
			t.Cleanup(func() {
				EnableLogArchive("", nil)
				SetLogRetention(nil)
				ResetLogStoreForTesting()
			})
			now := time.Now()
			segment := func(project string, hours, mb int) string {
				t.Helper()
				at := now.Add(-time.Duration(hours) * time.Hour)
				f, err := os.CreateTemp(dir, logArchivePrefix(project)+at.UTC().Format(time.DateOnly)+"-*.jsonl")
				if err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(f.Truncate(int64(mb)<<20), f.Close()); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(f.Name(), at, at); err != nil {
					t.Fatal(err)
				}
				return f.Name()
			}
			expired := segment("expired", 48, 1)
			oldest := segment("quiet", 6, 1)
			oldA := segment("a", 4, 3)
			oldB := segment("b", 3, 2)
			newA := segment("a", 2, 3)
			newB := segment("b", 1, 4)
			limits := &core.LogRetention{Days: 1, ProjectMB: 4, TotalMB: 8}
			enable := func() { EnableLogArchive(dir, func(err error) { t.Error(err) }) }
			if trigger == "startup" {
				SetLogRetention(limits)
				enable()
			} else {
				SetLogRetention(nil)
				enable()
				SetLogRetention(limits)
			}
			for _, path := range []string{expired, oldest, oldA, oldB} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("expected removal of %s: %v", path, err)
				}
			}
			for _, path := range []string{newA, newB} {
				if _, err := os.Stat(path); err != nil {
					t.Errorf("lost retained segment: %v", err)
				}
			}
		})
	}
}

func TestLogArchiveIgnoresUnrelatedFiles(t *testing.T) {
	dir := t.TempDir()
	prefix := logArchivePrefix("project")
	old := time.Now().AddDate(0, 0, -10)
	for _, name := range []string{
		strings.Repeat("z", 64) + "-2026-01-01-1.jsonl",
		prefix + "2026-02-30-1.jsonl",
		prefix + "2026-01-01-backup.jsonl",
		prefix + "2026-01-01-2.jsonl.bak",
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("unrelated"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := (logArchive{dir: dir}).read("project", "", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 4 {
		t.Fatalf("unrelated files: %v, %v", files, err)
	}
}

func TestLogArchivePrivatePermissionsAndByteBudgets(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	a := logArchive{dir: dir, retention: core.LogRetention{Days: 7, ProjectMB: 4, TotalMB: 8}}
	now := time.Now()
	write := func(project string, seq int64) {
		t.Helper()
		at := now.Add(time.Duration(seq) * time.Minute)
		entries := make([]LogLineEntry, 768)
		line := strings.Repeat("x", MaxLineLength)
		for i := range entries {
			entries[i] = LogLineEntry{Seq: seq*1000 + int64(i), Timestamp: at.UnixMilli(), Text: line}
		}
		if err := a.append(project, entries, at); err != nil {
			t.Fatal(err)
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			path := filepath.Join(dir, file.Name())
			if strings.HasPrefix(file.Name(), logArchivePrefix(project)) {
				if err := os.Chtimes(path, at, at); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	write("a", 1)
	write("a", 2)
	write("b", 3)
	write("c", 4)
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 2 {
		t.Fatalf("expected two retained segments: %v, %v", files, err)
	}
	for _, project := range []string{"b", "c"} {
		got, err := a.read(project, "", false, now.Add(5*time.Minute))
		if err != nil || len(got) != 768 {
			t.Fatalf("lost retained project %s: %d, %v", project, len(got), err)
		}
	}
	if runtime.GOOS != "windows" {
		for _, path := range []string{dir, filepath.Join(dir, files[0].Name()), filepath.Join(dir, files[1].Name())} {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm()&0077 != 0 {
				t.Fatalf("archive path is not private: %s, %v", path, err)
			}
		}
	}
}

func TestLogArchiveFullDiskKeepsSessionLogs(t *testing.T) {
	root := os.Getenv("POORCLOUD_TEST_FULL_DISK")
	if root == "" {
		t.Skip("requires a disposable, size-limited filesystem")
	}
	dir, err := os.MkdirTemp(root, "logs-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ResetLogStoreForTesting()
	var failures []error
	EnableLogArchive(dir, func(err error) { failures = append(failures, err) })
	t.Cleanup(func() { EnableLogArchive("", nil); ResetLogStoreForTesting() })
	for range 32 {
		AppendServiceLogs("project", "service", "run", []string{strings.Repeat("x", MaxLineLength)})
	}
	AppendServiceLogs("project", "service", "run", []string{"still live"})
	got := ReplayLogs("project", "service", true)
	if len(failures) != 1 || !errors.Is(failures[0], syscall.ENOSPC) || len(got) != 33 || got[32].Text != "still live" {
		t.Fatalf("full disk: %v, replayed %d records", failures, len(got))
	}
}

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
