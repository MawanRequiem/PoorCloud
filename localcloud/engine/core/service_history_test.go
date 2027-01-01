package core

import (
	"testing"
	"time"
)

func TestServiceHistoryResolutionsPreservePeaksAndGaps(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC).UnixMilli()
	cpuLow, cpuHigh := 2.5, 175.0
	samples := []serviceSample{
		{Timestamp: now - 120100, Run: "run", CPU: &cpuLow, Memory: 100},
		{Timestamp: now - 60000, Run: "run", CPU: &cpuHigh, Memory: 300},
		{Timestamp: now, Run: "run", CPU: &cpuLow, Memory: 200},
	}
	history := RollupServiceSamples(samples, now)
	var coverage int64
	var cpuPeak float64
	var memoryPeak float64
	for _, bucket := range history.FiveMinutes {
		coverage += bucket.Memory.CoverageMS
		if bucket.CPU.Peak > cpuPeak {
			cpuPeak = bucket.CPU.Peak
		}
		if bucket.Memory.Peak > memoryPeak {
			memoryPeak = bucket.Memory.Peak
		}
	}
	if coverage != 120100 {
		t.Fatalf("coverage=%d, want 120100", coverage)
	}
	if cpuPeak != cpuHigh || memoryPeak != 300 {
		t.Fatalf("peaks CPU=%v memory=%v, want CPU %v memory 300", cpuPeak, memoryPeak, cpuHigh)
	}
}

func TestServiceHistoryOldMinuteIntervalsAndOutOfOrderSamples(t *testing.T) {
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC).UnixMilli()
	cpu := 2.5
	samples := []serviceSample{
		{Timestamp: start + 120000, Run: "run", CPU: &cpu, Memory: 300},
		{Timestamp: start, Run: "run", CPU: &cpu, Memory: 100},
		{Timestamp: start + 60000, Run: "run", CPU: &cpu, Memory: 200},
	}
	first := RollupServiceSamples(samples, start+5*time.Minute.Milliseconds())
	second := RollupServiceSamples([]serviceSample{samples[1], samples[2], samples[0]}, start+5*time.Minute.Milliseconds())
	for i := range first.FiveMinutes {
		if first.FiveMinutes[i] != second.FiveMinutes[i] {
			t.Fatalf("out-of-order bucket %d differs: %+v != %+v", i, first.FiveMinutes[i], second.FiveMinutes[i])
		}
	}
	for _, index := range []int{0, 60} {
		bucket := first.FiveMinutes[index]
		if bucket.StartMS != start+int64(index)*1000 || bucket.Memory.CoverageMS != 1000 {
			t.Fatalf("observed 1s bucket %d: %+v", index, bucket)
		}
	}
	for group := range 2 {
		var coverage int64
		for _, bucket := range first.FiveMinutes[group*60 : (group+1)*60] {
			coverage += bucket.Memory.CoverageMS
		}
		if coverage != 60000 {
			t.Fatalf("minute group %d coverage=%d, want 60000", group, coverage)
		}
	}
	if first.FiveMinutes[0].Memory.Peak != 100 || first.FiveMinutes[60].Memory.Peak != 200 || first.FiveMinutes[120].Memory.CoverageMS != 0 {
		t.Fatalf("observed bucket peaks: first=%+v second=%+v", first.FiveMinutes[0], first.FiveMinutes[60])
	}
}

func TestLoadServiceHistoryWindowsPersistsRecentJitteredSamples(t *testing.T) {
	SetStorageDir(t.TempDir())
	t.Cleanup(ResetStorageDir)
	now := time.Now().UTC().Truncate(time.Second).Add(-10 * time.Second)
	cpuLow, cpuPeak := 25.0, 175.0
	for _, point := range []struct {
		at  time.Time
		cpu float64
		ram int64
	}{
		{now.Add(-120100 * time.Millisecond), cpuLow, 100},
		{now.Add(-60000 * time.Millisecond), cpuPeak, 300},
		{now, cpuLow, 200},
	} {
		if err := RecordServiceSample("project", "api", "run", point.at, &point.cpu, point.ram); err != nil {
			t.Fatal(err)
		}
	}

	history, err := LoadServiceHistoryWindows("project", "api")
	if err != nil {
		t.Fatal(err)
	}
	windows := []struct {
		name    string
		buckets []ServiceHistoryBucket
	}{
		{"five minutes", history.FiveMinutes},
		{"one hour", history.OneHour},
		{"24 hours", history.TwentyFourHours},
		{"seven days", history.SevenDays},
	}
	for _, window := range windows {
		t.Run(window.name, func(t *testing.T) {
			var observed []ServiceHistoryBucket
			for _, bucket := range window.buckets {
				if bucket.CPU.CoverageMS > 0 || bucket.Memory.CoverageMS > 0 {
					observed = append(observed, bucket)
				}
			}
			var coverage int64
			var cpuMax, memoryMax float64
			for _, bucket := range observed {
				coverage += bucket.Memory.CoverageMS
				if bucket.CPU.Peak > cpuMax {
					cpuMax = bucket.CPU.Peak
				}
				if bucket.Memory.Peak > memoryMax {
					memoryMax = bucket.Memory.Peak
				}
			}
			if coverage != 120100 {
				t.Fatalf("coverage=%d, want 120100", coverage)
			}
			if cpuMax != cpuPeak || memoryMax != 300 {
				t.Fatalf("peaks CPU=%v memory=%v, want CPU %v memory 300", cpuMax, memoryMax, cpuPeak)
			}
		})
	}
}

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
