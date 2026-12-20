package core

import (
	"testing"
	"time"
)

func TestHostRollupDoesNotDoubleCountClockRollback(t *testing.T) {
	base := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC).UnixMilli()
	low, high := 10.0, 90.0
	days := RollupHostSamples([]HostSample{
		{Timestamp: base, CPUPercent: &low},
		{Timestamp: base + 2000},
		{Timestamp: base + 1000, CPUPercent: &high},
		{Timestamp: base + 3000},
	}, base+3000, 3*time.Second)
	if len(days) != 1 || days[0].CPU.CoverageMS != 3000 || days[0].CPU.Mean < 36.66 || days[0].CPU.Mean > 36.67 || days[0].CPU.Peak != 90 {
		t.Fatalf("clock rollback: %+v", days)
	}
}

func TestHostRollupExcludesGapsAndMissingReadings(t *testing.T) {
	base := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC).UnixMilli()
	cpu10, cpu70, cpu99 := 10.0, 70.0, 99.0
	ram := int64(512)
	samples := []HostSample{
		{Timestamp: base - 1000, CPUPercent: &cpu10},
		{Timestamp: base + 1000, CPUPercent: &cpu70, MemoryAvailableMB: &ram},
		{Timestamp: base + 2000},
		{Timestamp: base + 10000, CPUPercent: &cpu99},
	}
	days := RollupHostSamples(samples, base+11000, 3*time.Second)
	if len(days) != 2 || days[0].CPU.CoverageMS != 1000 || days[0].CPU.Mean != 10 {
		t.Fatalf("previous day: %+v", days)
	}
	today := days[1]
	if today.CPU.CoverageMS != 2000 || today.CPU.Mean != 40 || today.CPU.Peak != 70 || today.MemoryAvailable.CoverageMS != 1000 || today.MemoryAvailable.Mean != 512 {
		t.Fatalf("current day: %+v", today)
	}
}
