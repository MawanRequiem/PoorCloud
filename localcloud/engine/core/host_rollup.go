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
	var days [7]HostDayRollup
	walkHistoryIntervals(len(samples), nowMS, maxGap, func(i int) (int64, int64) {
		return samples[i-1].Timestamp, samples[i].Timestamp
	}, func(i, index int, day, duration int64) {
		sample := samples[i-1]
		bucket := &days[index]
		bucket.DayStartMS = day
		if cpu := sample.CPUPercent; cpu != nil && *cpu >= 0 && *cpu <= 100 {
			bucket.CPU.add(*cpu, duration)
		}
		if mem := sample.MemoryAvailableMB; mem != nil && *mem >= 0 {
			bucket.MemoryAvailable.add(float64(*mem), duration)
		}
	})
	result := make([]HostDayRollup, 0, len(days))
	for _, day := range days {
		if day.CPU.CoverageMS != 0 || day.MemoryAvailable.CoverageMS != 0 {
			result = append(result, day)
		}
	}
	return result
}

func walkHistoryIntervals(count int, now int64, maxGap time.Duration, interval func(int) (int64, int64), add func(int, int, int64, int64)) {
	if now < 7*dayMS || maxGap < time.Millisecond {
		return
	}
	first := now/dayMS*dayMS - 6*dayMS
	endSeen := first
	for i := 1; i < count; i++ {
		start, end := interval(i)
		if start <= 0 || end <= start || end > now || end-start > maxGap.Milliseconds() || end <= endSeen {
			continue
		}
		for start = max(start, endSeen); start < end; {
			day := start / dayMS * dayMS
			next := min(end, day+dayMS)
			add(i, int((day-first)/dayMS), day, next-start)
			start = next
		}
		endSeen = end
	}
}

func (m *MetricRollup) add(value float64, ms int64) {
	m.CoverageMS += ms
	m.Mean += (value - m.Mean) * (float64(ms) / float64(m.CoverageMS))
	m.Peak = math.Max(m.Peak, value)
}
