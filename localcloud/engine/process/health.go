package process

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"
)

var healthProbes sync.Map // projectID -> context.CancelFunc

// StartHealthProbeForProject polls the local server every interval and
// reports whether something answers on its port. A connected tunnel says
// nothing about the app behind it; this does.
func StartHealthProbeForProject(projectID string, parentCtx context.Context, port int, interval time.Duration, emit func(alive bool)) {
	ctx, cancel := context.WithCancel(parentCtx)
	healthProbes.Store(projectID, cancel)

	client := &http.Client{Timeout: 1500 * time.Millisecond}
	url := fmt.Sprintf("http://127.0.0.1:%d/", port)

	go func() {
		defer func() {
			healthProbes.Delete(projectID)
			cancel()
		}()

		check := func() bool {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return false
			}
			resp, err := client.Do(req)
			if err != nil {
				return false
			}
			resp.Body.Close()
			return true
		}

		emit(check())

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				emit(check())
			}
		}
	}()
}

func StopHealthProbeForProject(projectID string) {
	if val, ok := healthProbes.Load(projectID); ok {
		if cancel, ok := val.(context.CancelFunc); ok {
			cancel()
		}
		healthProbes.Delete(projectID)
	}
}
