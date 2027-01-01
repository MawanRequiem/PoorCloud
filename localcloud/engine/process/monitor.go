package process

import (
	"context"
	"sync"
	"time"

	"localcloud/engine/core"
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

	go func() {
		defer func() {
			monitorManager.monitors.CompareAndDelete(key, owner)
			cancel()
		}()

		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()

		var prevCPUTime int64
		var prevSampleTime time.Time
		var nextHistorySample time.Time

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
				var measuredCPU *float64
				if elapsed := now.Sub(prevSampleTime).Seconds(); !prevSampleTime.IsZero() && elapsed > 0 && cpuTime >= prevCPUTime {
					cpuPercent = float64(cpuTime-prevCPUTime) / (elapsed * 10)
					measuredCPU = &cpuPercent
				}
				if projectID != "" && serviceID != "" && runID != "" && !now.Before(nextHistorySample) {
					nextHistorySample = now.Add(time.Second)
					_ = core.RecordServiceSample(projectID, serviceID, runID, now, measuredCPU, ramMB)
				}

				prevCPUTime = cpuTime
				prevSampleTime = now

				ramPercent := 0.0
				if limitMB > 0 {
					ramPercent = (float64(ramMB) / float64(limitMB)) * 100.0
				}

				emitFn("resource-usage", map[string]interface{}{
					"projectID":    projectID,
					"serviceID":    serviceID,
					"runID":        runID,
					"ramMB":        ramMB,
					"ramPercent":   ramPercent,
					"cpuPercent":   cpuPercent,
					"cpuAvailable": measuredCPU != nil,
					"timestamp":    now.UnixMilli(),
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
