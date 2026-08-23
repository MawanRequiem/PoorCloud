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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
