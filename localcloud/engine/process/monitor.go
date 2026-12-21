package process

import (
	"context"
	"sync"
	"time"
)

type MonitorManager struct {
	monitors sync.Map
}

type serviceMonitorKey struct {
	projectID string
	serviceID string
}

var monitorManager = &MonitorManager{}

func StartResourceMonitor(ctx context.Context, pid int, limitMB int64, emitFn func(string, interface{})) {
	StartResourceMonitorForProject("", ctx, pid, limitMB, 0, emitFn)
}

func StartResourceMonitorForProject(projectID string, parentCtx context.Context, pid int, limitMB int64, cpuLimitPercent int, emitFn func(string, interface{})) {
	StartResourceMonitorForService(projectID, "", "", parentCtx, pid, limitMB, cpuLimitPercent, emitFn)
}

// StartResourceMonitorForService samples one service process. A new run
// replaces only the monitor for the same project/service pair.
func StartResourceMonitorForService(projectID, serviceID, runID string, parentCtx context.Context, pid int, limitMB int64, cpuLimitPercent int, emitFn func(string, interface{})) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if emitFn == nil {
		emitFn = func(string, interface{}) {}
	}
	ctx, cancel := context.WithCancel(parentCtx)
	owner := &workerCancel{cancel: cancel}
	key := serviceMonitorKey{projectID: projectID, serviceID: serviceID}
	if old, ok := monitorManager.monitors.Swap(key, owner); ok {
		old.(*workerCancel).cancel()
	}

	// A process may legitimately use several cores; only clamp at the
	// configured CPU ceiling (never below 100% = one full core).
	cpuCap := float64(cpuLimitPercent)
	if cpuCap < 100 {
		cpuCap = 100
	}

	go func() {
		defer func() {
			monitorManager.monitors.CompareAndDelete(key, owner)
			cancel()
		}()

		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()

		var prevCPUTime int64
		var prevSampleTime time.Time

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				now := time.Now()
				ramMB, cpuTime, err := getProcessStats(pid)
				if err != nil {
					return
				}

				var cpuPercent float64
				if !prevSampleTime.IsZero() {
					timeDelta := now.Sub(prevSampleTime).Seconds()
					// Handle process reset or counter rollover without negative deltas
					if cpuTime < prevCPUTime {
						prevCPUTime = cpuTime
					}
					cpuDelta := float64(cpuTime-prevCPUTime) / 1000.0
					if timeDelta > 0 && cpuDelta >= 0 {
						cpuPercent = (cpuDelta / timeDelta) * 100.0
						if cpuPercent < 0 {
							cpuPercent = 0
						}
						// Do not clamp to cpuCap: actual CPU usage exceeding cap must remain visible
					}
				}

				prevCPUTime = cpuTime
				prevSampleTime = now

				ramPercent := 0.0
				if limitMB > 0 {
					ramPercent = (float64(ramMB) / float64(limitMB)) * 100.0
				}

				emitFn("resource-usage", map[string]interface{}{
					"projectID":  projectID,
					"serviceID":  serviceID,
					"runID":      runID,
					"ramMB":      ramMB,
					"ramPercent": ramPercent,
					"cpuPercent": cpuPercent,
					"timestamp":  now.UnixMilli(),
				})
			}
		}
	}()
}

func StopMonitorForProject(projectID string) {
	monitorManager.monitors.Range(func(key, value interface{}) bool {
		serviceKey, ok := key.(serviceMonitorKey)
		if ok && serviceKey.projectID == projectID {
			if monitorManager.monitors.CompareAndDelete(key, value) {
				value.(*workerCancel).cancel()
			}
		}
		return true
	})
}

func StopMonitorForService(projectID, serviceID string) {
	key := serviceMonitorKey{projectID: projectID, serviceID: serviceID}
	if value, ok := monitorManager.monitors.LoadAndDelete(key); ok {
		value.(*workerCancel).cancel()
	}
}
