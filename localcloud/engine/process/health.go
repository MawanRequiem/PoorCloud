package process

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"localcloud/engine/core"
)

type workerCancel struct{ cancel context.CancelFunc }

var healthProbes sync.Map // serviceHealthKey -> workerCancel

type serviceHealthKey struct {
	projectID string
	serviceID string
}

type HealthProbeConfig struct {
	Address             string
	Path                string
	ExpectedStatus      int
	StartupSeconds      int
	Interval            time.Duration
	PublicBindConfirmed bool
}

// LocalServiceURL builds a safe local HTTP endpoint for a service probe.
func LocalServiceURL(address string, port int, publicBindConfirmed bool) (*url.URL, error) {
	if err := core.ValidatePort(port); err != nil {
		return nil, err
	}
	if address == "" {
		address = "127.0.0.1"
	}
	if strings.HasPrefix(address, "[") && strings.HasSuffix(address, "]") {
		address = address[1 : len(address)-1]
	}
	ip := net.ParseIP(address)
	if ip == nil {
		return nil, fmt.Errorf("invalid IP address %q", address)
	}
	if ip.IsUnspecified() {
		if ip.To4() != nil {
			ip = net.IPv4(127, 0, 0, 1)
		} else {
			ip = net.IPv6loopback
		}
	}
	if !ip.IsLoopback() && !publicBindConfirmed {
		return nil, fmt.Errorf("non-loopback address requires confirmed public bind")
	}
	return &url.URL{Scheme: "http", Host: net.JoinHostPort(ip.String(), fmt.Sprint(port))}, nil
}

// LocalHealthURL builds a validated local HTTP health endpoint.
func LocalHealthURL(address string, port int, publicBindConfirmed bool, path string) (string, error) {
	baseURL, err := LocalServiceURL(address, port, publicBindConfirmed)
	if err != nil {
		return "", err
	}
	if path == "" {
		path = "/"
	}
	ref, err := url.Parse(path)
	if err != nil || ref.IsAbs() || ref.Host != "" || ref.Opaque != "" || ref.User != nil || strings.HasPrefix(path, "//") {
		return "", fmt.Errorf("invalid health path")
	}
	if !strings.HasPrefix(ref.Path, "/") {
		ref.Path = "/" + ref.Path
		if ref.RawPath != "" {
			ref.RawPath = "/" + ref.RawPath
		}
	}
	ref.Scheme = baseURL.Scheme
	ref.Host = baseURL.Host
	ref.Fragment = ""
	ref.RawFragment = ""
	return ref.String(), nil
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

	targetURL, urlErr := LocalHealthURL(cfg.Address, port, cfg.PublicBindConfirmed, cfg.Path)

	go func() {
		defer func() {
			healthProbes.CompareAndDelete(key, owner)
			cancel()
		}()

		check := func() bool {
			if urlErr != nil {
				return false
			}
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
