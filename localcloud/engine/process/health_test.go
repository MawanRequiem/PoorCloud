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

func TestHealthProbeLocalTargets(t *testing.T) {
	tests := []struct {
		name             string
		address          string
		path             string
		status           int
		handlerStatus    int
		redirectLocation string
		wantURI          string
		wantAlive        bool
	}{
		{name: "relative request URI", path: "health%2Fready?check=ok%2F1", status: http.StatusOK, handlerStatus: http.StatusOK, wantURI: "/health%2Fready?check=ok%2F1", wantAlive: true},
		{name: "default path", status: http.StatusOK, wantURI: "/", wantAlive: true},
		{name: "redirect", path: "/health", status: http.StatusOK, handlerStatus: http.StatusFound, wantURI: "/health", redirectLocation: "/redirect-target"},
		{name: "reject hostname", address: "localhost", path: "/health", status: http.StatusOK},
		{name: "reject authority-like path", path: "//example.com/health", status: http.StatusOK},
		{name: "reject malformed bracket", address: "[::1", path: "/health", status: http.StatusOK},
		{name: "reject malformed path", path: "/health%zz", status: http.StatusOK},
		{name: "reject absolute URL", path: "http://example.com/health", status: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := make(chan string, 2)
			srv := newIPv4TestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests <- r.RequestURI
				if r.URL.Path == "/redirect-target" {
					w.WriteHeader(http.StatusOK)
					return
				}
				if tt.redirectLocation != "" {
					http.Redirect(w, r, tt.redirectLocation, tt.handlerStatus)
					return
				}
				status := tt.handlerStatus
				if status == 0 {
					status = http.StatusOK
				}
				w.WriteHeader(status)
			}))

			port := srv.Listener.Addr().(*net.TCPAddr).Port
			events := make(chan bool, 1)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			StartHealthProbeForProjectWithConfig("probe-local-targets", ctx, port, HealthProbeConfig{
				Address: tt.address, Path: tt.path, ExpectedStatus: tt.status, Interval: time.Hour,
			}, func(alive bool) { events <- alive })

			select {
			case alive := <-events:
				if alive != tt.wantAlive {
					t.Fatalf("alive = %v, want %v", alive, tt.wantAlive)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("no health event received")
			}
			select {
			case uri := <-requests:
				if tt.wantURI == "" {
					t.Fatalf("unexpected request %q", uri)
				}
				if uri != tt.wantURI {
					t.Fatalf("request URI = %q, want %q", uri, tt.wantURI)
				}
			default:
				if tt.wantURI != "" {
					t.Fatalf("expected request URI %q", tt.wantURI)
				}
			}
			if tt.redirectLocation != "" {
				select {
				case uri := <-requests:
					t.Fatalf("redirect followed; second request %q", uri)
				default:
				}
			}
		})
	}
}
func TestLocalServiceURLPublicBindRequiresConfirmation(t *testing.T) {
	if _, err := LocalServiceURL("192.0.2.1", 8080, false); err == nil {
		t.Fatal("expected unconfirmed public bind to be rejected")
	}
}

// newIPv4TestServer avoids relying on sandbox or distrobox allowing an
// IPv6 loopback listener. Production health probes already use 127.0.0.1.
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
