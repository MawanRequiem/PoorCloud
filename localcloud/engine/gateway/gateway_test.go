package gateway

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newIPv4Backend(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen backend: %v", err)
	}
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: handler}}
	server.Start()
	t.Cleanup(server.Close)
	return server
}

func targetForServer(server *httptest.Server) BackendTarget {
	addr := server.Listener.Addr().(*net.TCPAddr)
	return BackendTarget{ServiceID: "backend", Address: "127.0.0.1", Port: addr.Port}
}

func TestGatewayRoutesAPIBeforeFrontendAndPreservesPrefix(t *testing.T) {
	backend := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Backend", "yes")
		fmt.Fprintf(w, "%s?%s|auth=%s", r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"))
	}))
	g, err := New(Config{
		Frontend:     http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("frontend")) }),
		Backend:      targetForServer(backend),
		AllowedHosts: []string{"app.example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}

	api := httptest.NewRequest(http.MethodGet, "http://app.example.com/api/users?active=1", nil)
	api.Header.Set("Authorization", "Bearer test")
	apiResponse := httptest.NewRecorder()
	g.serveHTTP(apiResponse, api)
	if apiResponse.Code != http.StatusOK || apiResponse.Body.String() != "/api/users?active=1|auth=Bearer test" {
		t.Fatalf("API response = %d %q", apiResponse.Code, apiResponse.Body.String())
	}
	if apiResponse.Header().Get("X-Backend") != "yes" {
		t.Fatal("API request did not reach backend")
	}

	frontend := httptest.NewRequest(http.MethodGet, "http://app.example.com/apix", nil)
	frontendResponse := httptest.NewRecorder()
	g.serveHTTP(frontendResponse, frontend)
	if frontendResponse.Code != http.StatusOK || frontendResponse.Body.String() != "frontend" {
		t.Fatalf("frontend response = %d %q", frontendResponse.Code, frontendResponse.Body.String())
	}
}

func TestGatewayStripPrefixAndBackendOnlyMode(t *testing.T) {
	backend := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(r.URL.Path)) }))
	g, err := New(Config{Backend: targetForServer(backend), AllowedHosts: []string{"127.0.0.1"}, StripAPIPrefix: true, RouteAllToBackend: true})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/users", strings.NewReader("body"))
	response := httptest.NewRecorder()
	g.serveHTTP(response, request)
	if response.Code != http.StatusOK || response.Body.String() != "/users" {
		t.Fatalf("stripped response = %d %q", response.Code, response.Body.String())
	}
}

func TestGatewayProxiesNonAPIRequestsToManagedFrontend(t *testing.T) {
	backend := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("backend")) }))
	frontend := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.URL.Path + "?" + r.URL.RawQuery))
	}))
	g, err := New(Config{Backend: targetForServer(backend), AllowedHosts: []string{"127.0.0.1"}, FrontendTarget: func() *BackendTarget {
		target := targetForServer(frontend)
		return &target
	}()})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/dashboard?tab=logs", nil)
	response := httptest.NewRecorder()
	g.serveHTTP(response, request)
	if response.Code != http.StatusOK || response.Body.String() != "/dashboard?tab=logs" {
		t.Fatalf("frontend response = %d %q", response.Code, response.Body.String())
	}
}

func TestGatewayCORSPreflightAndOriginRejection(t *testing.T) {
	backend := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	g, err := New(Config{Backend: targetForServer(backend), AllowedHosts: []string{"127.0.0.1"}, AllowedOrigins: []string{"https://frontend.example.com"}})
	if err != nil {
		t.Fatal(err)
	}

	preflight := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1/api/users", nil)
	preflight.Header.Set("Origin", "https://frontend.example.com")
	preflight.Header.Set("Access-Control-Request-Method", http.MethodPost)
	preflight.Header.Set("Access-Control-Request-Headers", "Authorization, Content-Type")
	preflightResponse := httptest.NewRecorder()
	g.serveHTTP(preflightResponse, preflight)
	if preflightResponse.Code != http.StatusNoContent || preflightResponse.Header().Get("Access-Control-Allow-Origin") != "https://frontend.example.com" {
		t.Fatalf("preflight response = %d headers=%v", preflightResponse.Code, preflightResponse.Header())
	}

	blocked := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/users", nil)
	blocked.Header.Set("Origin", "https://evil.example.com")
	blockedResponse := httptest.NewRecorder()
	g.serveHTTP(blockedResponse, blocked)
	if blockedResponse.Code != http.StatusForbidden {
		t.Fatalf("blocked origin status = %d, want 403", blockedResponse.Code)
	}

	badHeader := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1/api/users", nil)
	badHeader.Header.Set("Origin", "https://frontend.example.com")
	badHeader.Header.Set("Access-Control-Request-Method", http.MethodPost)
	badHeader.Header.Set("Access-Control-Request-Headers", "X-Not-Allowed")
	badHeaderResponse := httptest.NewRecorder()
	g.serveHTTP(badHeaderResponse, badHeader)
	if badHeaderResponse.Code != http.StatusForbidden {
		t.Fatalf("bad preflight status = %d, want 403", badHeaderResponse.Code)
	}
}

func TestGatewayRejectsTraversalAndMissingAPIDoesNotFallback(t *testing.T) {
	backend := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	g, err := New(Config{
		Frontend:     http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("INDEX")) }),
		Backend:      targetForServer(backend),
		AllowedHosts: []string{"127.0.0.1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/missing", nil),
		{Method: http.MethodGet, Host: "127.0.0.1", URL: &url.URL{Path: "/api/%2e%2e/secret", RawPath: "/api/%2e%2e/secret"}, Header: make(http.Header)},
	} {
		response := httptest.NewRecorder()
		g.serveHTTP(response, request)
		if response.Code != http.StatusNotFound || strings.Contains(response.Body.String(), "INDEX") {
			t.Fatalf("request %s returned %d %q", request.URL.String(), response.Code, response.Body.String())
		}
	}
}

func TestGatewayValidation(t *testing.T) {
	if _, err := New(Config{Backend: BackendTarget{ServiceID: "backend", Address: "8.8.8.8", Port: 3000}, RouteAllToBackend: true}); err == nil {
		t.Fatal("public backend address should be rejected")
	}
	if _, err := New(Config{AllowedOrigins: []string{"*"}, Frontend: http.NotFoundHandler()}); err == nil {
		t.Fatal("wildcard origin should be rejected")
	}
	if _, err := New(Config{Frontend: http.NotFoundHandler(), APIPrefix: ""}); err != nil {
		t.Fatalf("default API prefix should be accepted: %v", err)
	}
}

func TestGatewayURLLifetime(t *testing.T) {
	type listenCase struct{ network, address string }
	addresses := []listenCase{{network: "tcp4", address: "127.0.0.1:0"}}
	if listener, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		_ = listener.Close()
		addresses = append(addresses, listenCase{network: "tcp6", address: "[::1]:0"})
	}

	for _, listen := range addresses {
		t.Run(listen.network, func(t *testing.T) {
			g, err := New(Config{ListenAddress: listen.address, Frontend: http.NotFoundHandler()})
			if err != nil {
				t.Fatal(err)
			}
			if got := g.URL(); got != "" {
				t.Fatalf("URL before Start = %q, want empty", got)
			}
			if err := g.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				if err := g.Stop(ctx); err != nil {
					t.Errorf("stop gateway: %v", err)
				}
			})

			addr := g.Addr()
			gotURL := g.URL()
			parsed, err := url.Parse(gotURL)
			if err != nil || parsed.Scheme != "http" || parsed.Host != addr {
				t.Fatalf("URL = %q, want http scheme and host %q (parse error %v)", gotURL, addr, err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			if err := g.Stop(ctx); err != nil {
				cancel()
				t.Fatalf("stop gateway: %v", err)
			}
			cancel()
			if got := g.URL(); got != "" {
				t.Fatalf("URL after Stop = %q, want empty", got)
			}
			if got := g.Addr(); got != addr {
				t.Fatalf("Addr after Stop = %q, want retained %q", got, addr)
			}
			listener, err := net.Listen(listen.network, addr)
			if err != nil {
				t.Fatalf("rebind stopped gateway address %q: %v", addr, err)
			}
			_ = listener.Close()
		})
	}
}
