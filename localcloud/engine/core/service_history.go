package core

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"sync"
	"time"
)

const maxServiceDayBytes = 256 << 10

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
	if err := readDailyHistory(dir, now, maxServiceDayBytes, func(line []byte) {
		var sample serviceSample
		if json.Unmarshal(line, &sample) == nil && sample.Timestamp > 0 && sample.Run != "" {
			samples = append(samples, sample)
		}
	}); err != nil {
		return nil, err
	}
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
