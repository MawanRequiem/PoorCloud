package core

import (
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HostSample reports real host measurements. Null values mean unavailable.
// CPU uses consecutive counter reads; the first observation is not a sample.
type HostSample struct {
	Timestamp         int64    `json:"timestamp"`
	CPUPercent        *float64 `json:"cpuPercent"`
	MemoryAvailableMB *int64   `json:"memoryAvailableMB"`
	CPUStatus         string   `json:"cpuStatus"`
	MemoryStatus      string   `json:"memoryStatus"`
}

type cpuTimes struct{ busy, idle uint64 }

var hostSampler struct {
	sync.Mutex
	previous *cpuTimes
	cached   HostSample
}

func SampleHost() HostSample {
	hostSampler.Lock()
	defer hostSampler.Unlock()
	now := time.Now().UnixMilli()
	if last := hostSampler.cached.Timestamp; last > 0 && now >= last && now-last < 750 {
		return hostSampler.cached
	}
	counters, memory := readHostCounters()
	result := HostSample{Timestamp: now, MemoryAvailableMB: memory, CPUStatus: "unavailable", MemoryStatus: "unavailable"}
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		result.CPUStatus, result.MemoryStatus = "unsupported", "unsupported"
	}
	if memory != nil {
		result.MemoryStatus = "measured"
	}
	if counters != nil {
		result.CPUStatus = "sampling"
		if hostSampler.previous != nil {
			result.CPUPercent = cpuLoad(*hostSampler.previous, *counters)
			if result.CPUPercent != nil {
				result.CPUStatus = "measured"
			}
		}
	}
	hostSampler.previous = counters
	hostSampler.cached = result
	return result
}

func cpuLoad(old, next cpuTimes) *float64 {
	if next.busy < old.busy || next.idle < old.idle {
		return nil
	}
	busy, idle := float64(next.busy-old.busy), float64(next.idle-old.idle)
	if busy+idle == 0 {
		return nil
	}
	load := 100 * busy / (busy + idle)
	return &load
}

func memoryAvailable(stat string) *int64 {
	for _, line := range strings.Split(stat, "\n") {
		parts := strings.Fields(line)
		if len(parts) != 3 || parts[0] != "MemAvailable:" || parts[2] != "kB" {
			continue
		}
		kb, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || kb < 0 {
			return nil
		}
		mb := kb / 1024
		return &mb
	}
	return nil
}
