package projects

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWaitForTestRegistryRetriesUnavailableRegistry(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("request method = %q, want GET", r.Method)
		}
		if r.URL.Path != "/v2/" {
			t.Errorf("request path = %q, want /v2/", r.URL.Path)
		}
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()

	if err := waitForTestRegistry(context.Background(), server.Listener.Addr().String()); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got < 2 {
		t.Fatalf("registry requests = %d, want at least 2", got)
	}
}

func TestWaitForTestRegistryRetriesPersistentUnavailableRegistry(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("request method = %q, want GET", r.Method)
		}
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	if err := waitForTestRegistry(context.Background(), server.Listener.Addr().String()); err == nil {
		t.Fatal("accepted persistently unavailable registry")
	}
	if got := requests.Load(); got != 4 {
		t.Fatalf("registry requests = %d, want 4", got)
	}
}

func TestWaitForTestRegistryRefusesRedirects(t *testing.T) {
	var destinationRequests atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		destinationRequests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer destination.Close()
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", destination.URL)
		w.WriteHeader(http.StatusFound)
	}))
	defer registry.Close()

	if err := waitForTestRegistry(context.Background(), registry.Listener.Addr().String()); err == nil {
		t.Fatal("accepted redirected registry response")
	}
	if got := destinationRequests.Load(); got != 0 {
		t.Fatalf("redirect destination requests = %d, want 0", got)
	}
}

func TestWaitForTestRegistryRejectsUnsafeAddressesBeforeDial(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "127.0.0.1:0", "127.0.0.1:65536", "localhost:80", "http://127.0.0.1:80", "127.0.0.1:80/path"} {
		t.Run(address, func(t *testing.T) {
			err := waitForTestRegistry(context.Background(), address)
			if err == nil || !strings.Contains(err.Error(), "127.0.0.1 with an explicit port") {
				t.Fatalf("validation error = %v, want fixture-address validation error", err)
			}
		})
	}
}

func TestWaitForTestRegistryCancellationInterruptsActiveRequest(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- waitForTestRegistry(ctx, server.Listener.Addr().String()) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("registry request did not start")
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("waitForTestRegistry succeeded after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("waitForTestRegistry did not stop after cancellation")
	}
}

func TestWaitForTestRegistryDoesNotUseProxyEnvironment(t *testing.T) {
	var registryRequests atomic.Int32
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		registryRequests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer registry.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Errorf("registry request was routed through proxy")
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()

	for _, key := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		t.Setenv(key, proxy.URL)
	}
	for _, key := range []string{"NO_PROXY", "no_proxy"} {
		t.Setenv(key, "")
	}
	if err := waitForTestRegistry(context.Background(), registry.Listener.Addr().String()); err != nil {
		t.Fatal(err)
	}
	if got := registryRequests.Load(); got == 0 {
		t.Fatal("registry received no request")
	}
}
