package process

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHealthProbeReportsAliveAndDead(t *testing.T) {
	srv := newIPv4TestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	events := make(chan bool, 16)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	StartHealthProbeForProject("probe-test", ctx, port, 100*time.Millisecond, func(alive bool) {
		events <- alive
	})

	// Must report alive quickly.
	select {
	case v := <-events:
		if !v {
			t.Fatal("first probe should be alive")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no alive event")
	}

	srv.Close()

	// Must flip to dead within a couple of ticks.
	deadline := time.After(4 * time.Second)
	for {
		select {
		case v := <-events:
			if !v {
				return // observed the transition; pass
			}
		case <-deadline:
			t.Fatal("never reported dead after server closed")
		}
	}
}

func TestHealthProbeRejectsUnexpectedStatus(t *testing.T) {
	// Server returns 404
	srv := newIPv4TestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	events := make(chan bool, 16)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Configured to expect 200 OK. 404 must NOT be considered healthy!
	StartHealthProbeForProjectWithConfig("probe-test-status", ctx, port, HealthProbeConfig{
		Path:           "/",
		ExpectedStatus: 200,
		Interval:       100 * time.Millisecond,
	}, func(alive bool) {
		events <- alive
	})

	select {
	case v := <-events:
		if v {
			t.Fatal("expected alive to be false for 404 response when 200 is expected")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no alive event received")
	}
}

func TestHealthProbeCustomPath(t *testing.T) {
	requestedPath := ""
	srv := newIPv4TestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	events := make(chan bool, 16)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	StartHealthProbeForProjectWithConfig("probe-test-path", ctx, port, HealthProbeConfig{
		Path:           "/api/healthz",
		ExpectedStatus: 200,
		Interval:       100 * time.Millisecond,
	}, func(alive bool) {
		events <- alive
	})

	select {
	case v := <-events:
		if !v {
			t.Fatal("expected alive to be true for /api/healthz returning 200")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no alive event received")
	}

	if requestedPath != "/api/healthz" {
		t.Fatalf("expected requested path /api/healthz, got %q", requestedPath)
	}
}

// newIPv4TestServer avoids relying on the sandbox or distrobox allowing an
// IPv6 loopback listener. Production health probes already use 127.0.0.1.
func newIPv4TestServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen on IPv4 loopback: %v", err)
	}
	srv := &httptest.Server{Listener: listener, Config: &http.Server{Handler: handler}}
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}
