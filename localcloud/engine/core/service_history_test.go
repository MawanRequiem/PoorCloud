package core

import (
	"testing"
	"time"
)

func TestServiceHistoryKeepsRunsAndSourcesSeparate(t *testing.T) {
	SetStorageDir(t.TempDir())
	t.Cleanup(ResetStorageDir)
	now := time.Now().UTC().Truncate(time.Minute)
	cpu, ram := 250.0, int64(500)
	for _, point := range []struct {
		service, run string
		at           time.Time
		cpu          *float64
	}{
		{"api", "old", now.Add(-3 * time.Minute), &cpu},
		{"api", "new", now.Add(-2 * time.Minute), nil},
		{"web", "new", now.Add(-2 * time.Minute), &cpu},
		{"api", "new", now.Add(-time.Minute), &cpu},
		{"api", "new", now, &cpu},
	} {
		if err := RecordServiceSample("project", point.service, point.run, point.at, point.cpu, ram); err != nil {
			t.Fatal(err)
		}
	}
	days, err := LoadServiceHistory("project", "api")
	if err != nil {
		t.Fatal(err)
	}
	var cpuMS, ramMS int64
	for _, day := range days {
		cpuMS += day.CPU.CoverageMS
		ramMS += day.Memory.CoverageMS
		if day.CPU.CoverageMS > 0 && day.CPU.Mean != cpu {
			t.Fatalf("invalid CPU average: %+v", day)
		}
	}
	if cpuMS != 60000 || ramMS != 120000 {
		t.Fatalf("CPU coverage=%d; RAM coverage=%d", cpuMS, ramMS)
	}
}
