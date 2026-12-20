package process

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"
)

type workerCancel struct{ cancel context.CancelFunc }

var healthProbes sync.Map // serviceHealthKey -> workerCancel

type serviceHealthKey struct {
	projectID string
	serviceID string
}

type HealthProbeConfig struct {
	Address        string
	Path           string
	ExpectedStatus int
	StartupSeconds int
	Interval       time.Duration
}

// StartHealthProbeForProject polls the local server every interval and
// reports whether something answers on its port. A connected tunnel says
// nothing about the app behind it; this does.
func StartHealthProbeForProject(projectID string, parentCtx context.Context, port int, interval time.Duration, emit func(alive bool)) {
	StartHealthProbeForProjectWithConfig(projectID, parentCtx, port, HealthProbeConfig{
		Path:           "/",
		ExpectedStatus: 200,
		Interval:       interval,
	}, emit)
}

// StartHealthProbeForProjectWithConfig polls using the specified health configuration.
func StartHealthProbeForProjectWithConfig(projectID string, parentCtx context.Context, port int, cfg HealthProbeConfig, emit func(alive bool)) {
	StartHealthProbeForService(projectID, "", "", parentCtx, port, cfg, emit)
}

// StartHealthProbeForService polls one service endpoint. Starting a new run
// replaces only the probe for the same project/service pair.
func StartHealthProbeForService(projectID, serviceID, runID string, parentCtx context.Context, port int, cfg HealthProbeConfig, emit func(alive bool)) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if emit == nil {
		emit = func(bool) {}
	}
	ctx, cancel := context.WithCancel(parentCtx)
	owner := &workerCancel{cancel: cancel}
	key := serviceHealthKey{projectID: projectID, serviceID: serviceID}
	if old, ok := healthProbes.Swap(key, owner); ok {
		old.(*workerCancel).cancel()
	}

	client := &http.Client{
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		Timeout:   1500 * time.Millisecond,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse // Do not follow redirects
		},
	}

	path := cfg.Path
	if path == "" {
		path = "/"
	}
	if path[0] != '/' {
		path = "/" + path
	}
	address := cfg.Address
	if address == "" {
		address = "127.0.0.1"
	}
	targetURL := "http://" + net.JoinHostPort(address, fmt.Sprint(port)) + path

	go func() {
		defer func() {
			healthProbes.CompareAndDelete(key, owner)
			cancel()
		}()

		check := func() bool {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
			if err != nil {
				return false
			}
			resp, err := client.Do(req)
			if err != nil {
				return false
			}
			resp.Body.Close()

			if cfg.ExpectedStatus > 0 {
				return resp.StatusCode == cfg.ExpectedStatus
			}
			// When expectedStatus is unspecified, standard 2xx/3xx are healthy
			return resp.StatusCode >= 200 && resp.StatusCode < 400
		}

		emit(check())

		interval := cfg.Interval
		if interval <= 0 {
			interval = 5 * time.Second
		}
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
	healthProbes.Range(func(key, value interface{}) bool {
		serviceKey, ok := key.(serviceHealthKey)
		if ok && serviceKey.projectID == projectID {
			if healthProbes.CompareAndDelete(key, value) {
				value.(*workerCancel).cancel()
			}
		}
		return true
	})
}

func StopHealthProbeForService(projectID, serviceID string) {
	key := serviceHealthKey{projectID: projectID, serviceID: serviceID}
	if value, ok := healthProbes.LoadAndDelete(key); ok {
		value.(*workerCancel).cancel()
	}
}
