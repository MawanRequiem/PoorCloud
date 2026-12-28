package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadDailyHistoryEnforcesExactByteLimit(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		contents string
		maxBytes int64
		want     []string
		wantErr  bool
	}{
		{name: "exact limit", contents: "one\ntwo\n", maxBytes: 8, want: []string{"one", "two"}},
		{name: "one byte over", contents: "one\ntwo!\n", maxBytes: 8, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, now.Format(hostDayLayout)+".jsonl")
			if err := os.WriteFile(path, []byte(tc.contents), 0600); err != nil {
				t.Fatal(err)
			}
			var got []string
			err := readDailyHistory(dir, now, tc.maxBytes, func(line []byte) {
				got = append(got, string(line))
			})
			if (err != nil) != tc.wantErr {
				t.Fatalf("readDailyHistory error = %v, wantErr %v", err, tc.wantErr)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("received %q, want %q", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("received %q, want %q", got, tc.want)
				}
			}
		})
	}
}

func TestReadDailyHistoryRejectsExcessObservations(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(dir, now.Format(hostDayLayout)+".jsonl")
	if err := os.WriteFile(path, []byte("first\nsecond\nthird\n"), 0600); err != nil {
		t.Fatal(err)
	}
	count := 0
	err := readDailyHistoryBounded(dir, now, 1024, 2, func([]byte) { count++ })
	if err == nil || count != 2 {
		t.Fatalf("read count=%d, err=%v; want limit error after 2 observations", count, err)
	}
}

func TestHostHistoryDoesNotGrowPastDailyBudget(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(dir, "2026-01-08.jsonl")
	if err := os.WriteFile(path, make([]byte, maxHostDayBytes), 0600); err != nil {
		t.Fatal(err)
	}
	if err := appendHostHistory(dir, HostSample{Timestamp: at.UnixMilli()}); err == nil {
		t.Fatal("write beyond daily storage budget succeeded")
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() != maxHostDayBytes {
		t.Fatalf("rejected append changed history: %v, %v", info, err)
	}
}

func TestHostHistorySurvivesPartialWritesAndExpiresOldDays(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	cpu := 25.0
	for _, at := range []time.Time{now.AddDate(0, 0, -7), now.Add(-2 * time.Minute)} {
		if err := appendHostHistory(dir, HostSample{Timestamp: at.UnixMilli(), CPUPercent: &cpu}); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "2026-01-08.jsonl")
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"timestamp":`); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := appendHostHistory(dir, HostSample{Timestamp: now.Add(-time.Minute).UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	got, err := readHostHistory(dir, now)
	if err != nil || len(got) != 1 || got[0].CPU.CoverageMS != 60_000 || got[0].CPU.Mean != 25 {
		t.Fatalf("history: %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "2026-01-01.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("expired history remains: %v", err)
	}
}
