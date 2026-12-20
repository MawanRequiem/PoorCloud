package core

import (
	"math"
	"time"
)

const dayMS = int64(24 * time.Hour / time.Millisecond)

type MetricRollup struct {
	Mean       float64 `json:"mean"`
	Peak       float64 `json:"peak"`
	CoverageMS int64   `json:"coverageMS"`
}

type HostDayRollup struct {
	DayStartMS      int64        `json:"dayStartMS"`
	CPU             MetricRollup `json:"cpu"`
	MemoryAvailable MetricRollup `json:"memoryAvailable"`
}

// RollupHostSamples weights each reading until the next observation. Missing
// readings, oversized gaps, and overlapping intervals after clock changes do
// not contribute. The last sample has no observed interval yet.
func RollupHostSamples(samples []HostSample, nowMS int64, maxGap time.Duration) []HostDayRollup {
	if nowMS < 7*dayMS || maxGap < time.Millisecond {
		return nil
	}
	first := nowMS/dayMS*dayMS - 6*dayMS
	var days [7]HostDayRollup
	endSeen := first
	for i := 1; i < len(samples); i++ {
		sample, end := samples[i-1], samples[i].Timestamp
		if sample.Timestamp <= 0 || end <= sample.Timestamp || end > nowMS || end-sample.Timestamp > maxGap.Milliseconds() || end <= endSeen {
			continue
		}
		for start := max(sample.Timestamp, endSeen); start < end; {
			day := start / dayMS * dayMS
			next := min(end, day+dayMS)
			bucket := &days[(day-first)/dayMS]
			bucket.DayStartMS = day
			if cpu := sample.CPUPercent; cpu != nil && *cpu >= 0 && *cpu <= 100 {
				bucket.CPU.add(*cpu, next-start)
			}
			if mem := sample.MemoryAvailableMB; mem != nil && *mem >= 0 {
				bucket.MemoryAvailable.add(float64(*mem), next-start)
			}
			start = next
		}
		endSeen = end
	}
	result := make([]HostDayRollup, 0, len(days))
	for _, day := range days {
		if day.CPU.CoverageMS != 0 || day.MemoryAvailable.CoverageMS != 0 {
			result = append(result, day)
		}
	}
	return result
}

func (m *MetricRollup) add(value float64, ms int64) {
	m.CoverageMS += ms
	m.Mean += (value - m.Mean) * (float64(ms) / float64(m.CoverageMS))
	m.Peak = math.Max(m.Peak, value)
}
