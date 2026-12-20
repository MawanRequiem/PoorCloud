package process

import (
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const (
	MaxLinesPerProject = 1000
	MaxBytesPerProject = 2 * 1024 * 1024  // 2 MiB
	MaxTotalBytes      = 20 * 1024 * 1024 // 20 MiB
	MaxLineLength      = 4096             // Bound individual line length
)

type LogLineEntry struct {
	Seq       int64  `json:"seq"`
	RunID     string `json:"runId"`
	ServiceID string `json:"serviceId,omitempty"`
	Timestamp int64  `json:"timestamp"` // Unix millisecond timestamp
	Text      string `json:"text"`
}

type logRingKey struct {
	projectID string
	serviceID string
}

type ProjectLogRing struct {
	mu           sync.RWMutex
	key          logRingKey
	entries      []LogLineEntry
	byteSize     int
	seqCounter   int64
	droppedLines int64
	lastActive   time.Time
}

type LogRingStore struct {
	mu      sync.Mutex
	rings   map[logRingKey]*ProjectLogRing
	nextSeq atomic.Int64
}

var globalLogStore = &LogRingStore{
	rings: make(map[logRingKey]*ProjectLogRing),
}

func (s *LogRingStore) getOrCreate(key logRingKey) *ProjectLogRing {
	s.mu.Lock()
	defer s.mu.Unlock()

	ring, exists := s.rings[key]
	if !exists {
		ring = &ProjectLogRing{
			key:        key,
			entries:    make([]LogLineEntry, 0, 128),
			lastActive: time.Now(),
		}
		s.rings[key] = ring
	}
	return ring
}

func (s *LogRingStore) evictOldestIfNeeded() {
	s.mu.Lock()
	defer s.mu.Unlock()

	totalBytes := 0
	for _, r := range s.rings {
		r.mu.RLock()
		totalBytes += r.byteSize
		r.mu.RUnlock()
	}

	for totalBytes > MaxTotalBytes && len(s.rings) > 1 {
		var oldestID logRingKey
		var oldestTime time.Time
		first := true

		for id, r := range s.rings {
			r.mu.RLock()
			t := r.lastActive
			r.mu.RUnlock()

			if first || t.Before(oldestTime) {
				oldestTime = t
				oldestID = id
				first = false
			}
		}

		if !first {
			r := s.rings[oldestID]
			r.mu.RLock()
			b := r.byteSize
			r.mu.RUnlock()
			totalBytes -= b
			delete(s.rings, oldestID)
		} else {
			break
		}
	}
}

// AppendProjectLogs records log lines in the compatibility project ring.
func AppendProjectLogs(projectID, runID string, lines []string) {
	AppendServiceLogs(projectID, "", runID, lines)
}

// AppendServiceLogs records log lines in a service-scoped in-memory ring.
// serviceID may be empty for callers using the legacy project-only API.
func AppendServiceLogs(projectID, serviceID, runID string, lines []string) {
	if len(lines) == 0 {
		return
	}
	ring := globalLogStore.getOrCreate(logRingKey{projectID: projectID, serviceID: serviceID})

	ring.mu.Lock()
	now := time.Now().UnixMilli()
	ring.lastActive = time.Now()

	batch := make([]LogLineEntry, 0, len(lines))
	for _, line := range lines {
		if len(line) > MaxLineLength {
			line = line[:MaxLineLength] + "… (truncated)"
		}
		ring.seqCounter = globalLogStore.nextSeq.Add(1)
		entry := LogLineEntry{
			Seq:       ring.seqCounter,
			RunID:     runID,
			ServiceID: serviceID,
			Timestamp: now,
			Text:      line,
		}
		entryBytes := len(line) + 32

		// Enforce capacity: prune oldest line if exceeded
		for (len(ring.entries) >= MaxLinesPerProject || ring.byteSize+entryBytes > MaxBytesPerProject) && len(ring.entries) > 0 {
			dropped := ring.entries[0]
			ring.byteSize -= len(dropped.Text) + 32
			ring.entries = ring.entries[1:]
			ring.droppedLines++
		}

		ring.entries = append(ring.entries, entry)
		batch = append(batch, entry)
		ring.byteSize += entryBytes
	}
	ring.mu.Unlock()

	globalLogStore.evictOldestIfNeeded()
	retainLogBatch(projectID, batch)
}

// GetProjectLogs returns all service logs for a project in global sequence order.
func GetProjectLogs(projectID string) []LogLineEntry {
	return getLogsForProject(projectID, false, "")
}

// GetServiceLogs returns a copy of the recorded logs for one service.
func GetServiceLogs(projectID, serviceID string) []LogLineEntry {
	return getLogsForProject(projectID, true, serviceID)
}

func getLogsForProject(projectID string, exactService bool, serviceID string) []LogLineEntry {
	globalLogStore.mu.Lock()
	rings := make([]*ProjectLogRing, 0)
	for key, ring := range globalLogStore.rings {
		if key.projectID != projectID || (exactService && key.serviceID != serviceID) {
			continue
		}
		rings = append(rings, ring)
	}
	globalLogStore.mu.Unlock()

	if len(rings) == 0 {
		return []LogLineEntry{}
	}

	result := make([]LogLineEntry, 0)
	for _, ring := range rings {
		ring.mu.RLock()
		result = append(result, ring.entries...)
		ring.mu.RUnlock()
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Seq < result[j].Seq })
	return result
}

// ReplayLogs combines recent memory and persisted history without duplicating
// events that have already been written to disk.
func ReplayLogs(projectID, serviceID string, exact bool) []LogLineEntry {
	history, _ := loadArchivedLogs(projectID, serviceID, exact)
	live := getLogsForProject(projectID, exact, serviceID)
	if len(history) == 0 {
		return live
	}
	merged := append(history, live...)
	sort.Slice(merged, func(i, j int) bool { return merged[i].Seq < merged[j].Seq })
	merged = slices.CompactFunc(merged, func(a, b LogLineEntry) bool { return a.Seq == b.Seq })
	return merged[max(0, len(merged)-MaxLinesPerProject):]
}

// ClearProjectLogs clears recorded logs for every service in a project.
func ClearProjectLogs(projectID string) {
	globalLogStore.mu.Lock()
	rings := make([]*ProjectLogRing, 0)
	for key, ring := range globalLogStore.rings {
		if key.projectID == projectID {
			rings = append(rings, ring)
		}
	}
	globalLogStore.mu.Unlock()

	for _, ring := range rings {
		ring.mu.Lock()
		ring.entries = make([]LogLineEntry, 0, 128)
		ring.byteSize = 0
		ring.mu.Unlock()
	}
}

// ClearServiceLogs clears one service's recorded logs.
func ClearServiceLogs(projectID, serviceID string) {
	globalLogStore.mu.Lock()
	ring := globalLogStore.rings[logRingKey{projectID: projectID, serviceID: serviceID}]
	globalLogStore.mu.Unlock()
	if ring == nil {
		return
	}
	ring.mu.Lock()
	ring.entries = make([]LogLineEntry, 0, 128)
	ring.byteSize = 0
	ring.mu.Unlock()
}

// ResetLogStoreForTesting resets the in-memory log store.
func ResetLogStoreForTesting() {
	globalLogStore.mu.Lock()
	defer globalLogStore.mu.Unlock()
	globalLogStore.rings = make(map[logRingKey]*ProjectLogRing)
	globalLogStore.nextSeq.Store(0)
}
