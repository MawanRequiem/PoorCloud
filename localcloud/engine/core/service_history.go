package core

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const maxServiceDayBytes = 16 << 20
const maxServiceHistoryObservations = 7 * 24 * 60 * 60

var serviceHistoryMu sync.Mutex

type ServiceDayRollup struct {
	DayStartMS int64        `json:"dayStartMS"`
	CPU        MetricRollup `json:"cpu"`
	Memory     MetricRollup `json:"memory"`
}

type serviceSample struct {
	Timestamp int64    `json:"timestamp"`
	Run       string   `json:"run"`
	CPU       *float64 `json:"cpu,omitempty"`
	Memory    int64    `json:"memory"`
}

func serviceHistoryDir(project, service string) (string, error) {
	base, err := GetStorageDir()
	if err != nil {
		return "", err
	}
	name := sha256.Sum256([]byte(project + "\x00" + service))
	return filepath.Join(base, "service-metrics", fmt.Sprintf("%x", name)), nil
}

// RecordServiceSample stores one process observation. Missing CPU readings
// and intervals crossing distinct process owners never count towards means.
func RecordServiceSample(project, service, run string, at time.Time, cpu *float64, ram int64) error {
	if project == "" || service == "" || run == "" || ram < 0 {
		return fmt.Errorf("missing service sample identity or memory")
	}
	if cpu != nil && (*cpu < 0 || math.IsNaN(*cpu) || math.IsInf(*cpu, 0)) {
		cpu = nil
	}
	dir, err := serviceHistoryDir(project, service)
	if err != nil {
		return err
	}
	serviceHistoryMu.Lock()
	defer serviceHistoryMu.Unlock()
	return appendDailyHistory(dir, at, maxServiceDayBytes, serviceSample{at.UnixMilli(), run, cpu, ram})
}

func LoadServiceHistory(project, service string) ([]ServiceDayRollup, error) {
	dir, err := serviceHistoryDir(project, service)
	if err != nil {
		return nil, err
	}
	serviceHistoryMu.Lock()
	defer serviceHistoryMu.Unlock()
	now := time.Now()
	var samples []serviceSample
	if err := readDailyHistoryBounded(dir, now, maxServiceDayBytes, maxServiceHistoryObservations, func(line []byte) {
		var sample serviceSample
		if json.Unmarshal(line, &sample) == nil && sample.Timestamp > 0 && sample.Run != "" {
			samples = append(samples, sample)
		}
	}); err != nil {
		return nil, err
	}
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].Timestamp < samples[j].Timestamp })
	var days [7]ServiceDayRollup
	walkHistoryIntervals(len(samples), now.UnixMilli(), 2*time.Minute, func(i int) (int64, int64) {
		if samples[i-1].Run != samples[i].Run {
			return 0, 0
		}
		return samples[i-1].Timestamp, samples[i].Timestamp
	}, func(i, index int, day, duration int64) {
		bucket := &days[index]
		bucket.DayStartMS = day
		sample := samples[i-1]
		if sample.CPU != nil && *sample.CPU >= 0 {
			bucket.CPU.add(*sample.CPU, duration)
		}
		if sample.Memory >= 0 {
			bucket.Memory.add(float64(sample.Memory), duration)
		}
	})
	result := make([]ServiceDayRollup, 0, len(days))
	for _, day := range days {
		if day.Memory.CoverageMS > 0 || day.CPU.CoverageMS > 0 {
			result = append(result, day)
		}
	}
	return result, nil
}

// ServiceHistoryWindow holds fixed-duration buckets. Empty metric coverage marks
// unavailable readings; the first bucket may begin at a partial interval.
type ServiceHistoryBucket struct {
	StartMS int64        `json:"startMS"`
	CPU     MetricRollup `json:"cpu"`
	Memory  MetricRollup `json:"memory"`
}
type ServiceHistory struct {
	FiveMinutes     []ServiceHistoryBucket `json:"fiveMinutes"`
	OneHour         []ServiceHistoryBucket `json:"oneHour"`
	TwentyFourHours []ServiceHistoryBucket `json:"twentyFourHours"`
	SevenDays       []ServiceHistoryBucket `json:"sevenDays"`
}

func LoadServiceHistoryWindows(project, service string) (ServiceHistory, error) {
	dir, err := serviceHistoryDir(project, service)
	if err != nil {
		return ServiceHistory{}, err
	}
	serviceHistoryMu.Lock()
	defer serviceHistoryMu.Unlock()
	now := time.Now()
	var samples []serviceSample
	if err := readDailyHistoryBounded(dir, now, maxServiceDayBytes, maxServiceHistoryObservations, func(line []byte) {
		var sample serviceSample
		if json.Unmarshal(line, &sample) == nil && sample.Timestamp > 0 && sample.Run != "" {
			samples = append(samples, sample)
		}
	}); err != nil {
		return ServiceHistory{}, err
	}
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].Timestamp < samples[j].Timestamp })
	return rollupOrderedServiceSamples(samples, now.UnixMilli()), nil
}

func RollupServiceSamples(samples []serviceSample, nowMS int64) ServiceHistory {
	ordered := append([]serviceSample(nil), samples...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Timestamp < ordered[j].Timestamp })
	return rollupOrderedServiceSamples(ordered, nowMS)
}

func rollupOrderedServiceSamples(ordered []serviceSample, nowMS int64) ServiceHistory {
	var history ServiceHistory
	history.FiveMinutes = rollupServiceWindow(ordered, nowMS, time.Minute*5, time.Second)
	history.OneHour = rollupServiceWindow(ordered, nowMS, time.Hour, 10*time.Second)
	history.TwentyFourHours = rollupServiceWindow(ordered, nowMS, 24*time.Hour, time.Minute)
	history.SevenDays = rollupServiceWindow(ordered, nowMS, 7*24*time.Hour, 5*time.Minute)
	return history
}

func rollupServiceWindow(samples []serviceSample, nowMS int64, span, resolution time.Duration) []ServiceHistoryBucket {

	spanMS, stepMS := span.Milliseconds(), resolution.Milliseconds()
	count := int(spanMS / stepMS)
	out := make([]ServiceHistoryBucket, count)
	start := nowMS - spanMS
	for i := range out {
		out[i].StartMS = start + int64(i)*stepMS
	}
	for i := 1; i < len(samples); i++ {
		prev, next := samples[i-1], samples[i]
		delta := next.Timestamp - prev.Timestamp
		if prev.Run != next.Run || !validServiceSampleInterval(delta) {
			continue
		}
		lo := max(prev.Timestamp, start)
		hi := min(next.Timestamp, nowMS)
		for at := lo; at < hi; {
			idx := int((at - start) / stepMS)
			if idx < 0 || idx >= len(out) {
				break
			}
			end := min(hi, start+int64(idx+1)*stepMS)
			if prev.CPU != nil {
				out[idx].CPU.add(*prev.CPU, end-at)
			}
			out[idx].Memory.add(float64(prev.Memory), end-at)
			at = end
		}
	}
	return out
}

func validServiceSampleInterval(delta int64) bool {
	return delta >= 800 && delta <= 1200 || delta >= 4000 && delta <= 6000 || delta >= 48000 && delta <= 72000
}
