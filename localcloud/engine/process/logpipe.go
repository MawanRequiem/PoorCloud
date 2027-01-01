package process

import (
	"context"
	"sync"
	"time"
)

type LogPipeManager struct {
	pipes sync.Map
}

type servicePipeKey struct {
	projectID string
	serviceID string
}

var logPipeManager = &LogPipeManager{}

func StartLogPipe(ctx context.Context, logChan <-chan string, emitFn func(eventName string, data interface{})) {
	StartLogPipeForProject("", "", ctx, logChan, emitFn)
}

func StartLogPipeForProject(projectID string, runID string, parentCtx context.Context, logChan <-chan string, emitFn func(eventName string, data interface{})) {
	StartLogPipeForService(projectID, "", runID, parentCtx, logChan, emitFn)
}

// StartLogPipeForService owns one batching worker for a project's service.
// Starting a new run for that service replaces only the previous run of the
// same service; sibling services continue streaming independently.
func StartLogPipeForService(projectID, serviceID, runID string, parentCtx context.Context, logChan <-chan string, emitFn func(eventName string, data interface{})) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if emitFn == nil {
		emitFn = func(string, interface{}) {}
	}
	ctx, cancel := context.WithCancel(parentCtx)
	owner := &workerCancel{cancel: cancel}
	key := servicePipeKey{projectID: projectID, serviceID: serviceID}
	if old, ok := logPipeManager.pipes.Swap(key, owner); ok {
		old.(*workerCancel).cancel()
	}

	go func() {
		defer func() {
			logPipeManager.pipes.CompareAndDelete(key, owner)
			cancel()
		}()

		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()

		var batch []string
		batchBytes := 0
		flush := func() {
			if len(batch) == 0 {
				return
			}
			AppendServiceLogs(projectID, serviceID, runID, batch)
			emitFn("process-log", map[string]interface{}{
				"projectID": projectID,
				"serviceID": serviceID,
				"runID":     runID,
				"lines":     append([]string(nil), batch...),
			})
			batch = batch[:0]
			batchBytes = 0
		}

		for {
			select {
			case <-ctx.Done():
				flush()
				return
			case line, ok := <-logChan:
				if !ok {
					flush()
					return
				}
				if len(line) > MaxLineLength {
					line = line[:MaxLineLength]
				}
				if len(batch) >= 128 || batchBytes+len(line) > 64*1024 {
					flush()
				}
				batch = append(batch, line)
				batchBytes += len(line)
			case <-ticker.C:
				flush()
			}
		}
	}()
}

func StopLogPipeForProject(projectID string) {
	logPipeManager.pipes.Range(func(key, value interface{}) bool {
		serviceKey, ok := key.(servicePipeKey)
		if ok && serviceKey.projectID == projectID {
			if logPipeManager.pipes.CompareAndDelete(key, value) {
				value.(*workerCancel).cancel()
			}
		}
		return true
	})
}

func StopLogPipeForService(projectID, serviceID string) {
	key := servicePipeKey{projectID: projectID, serviceID: serviceID}
	if value, ok := logPipeManager.pipes.LoadAndDelete(key); ok {
		value.(*workerCancel).cancel()
	}
}
