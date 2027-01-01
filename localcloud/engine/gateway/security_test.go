package gateway

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func startTestGateway(t *testing.T, cfg Config) *Gateway {
	t.Helper()
	g, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = g.Stop(ctx)
	})
	return g
}

func eventually(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for !condition() {
		select {
		case <-deadline:
			t.Fatal("condition did not become true")
		case <-ticker.C:
		}
	}
}

func connectionCount(g *Gateway) int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.connections)
}

func TestGatewayRejectsInvalidNetworkConfiguration(t *testing.T) {
	for _, address := range []string{"0.0.0.0:3000", "[::]:3000", "localhost:3000", ":3000", "127.0.0.1:-1", "127.0.0.1:65536"} {
		t.Run(address, func(t *testing.T) {
			if _, err := New(Config{Frontend: http.NotFoundHandler(), ListenAddress: address}); err == nil {
				t.Fatal("unsafe listener was accepted")
			}
		})
	}
	for _, host := range []string{"example.com:bogus", "example.com:65536", "example.com:", "example.com:0", "*.example.com", "user@example.com", "example.com\\path", "bad\x00host", "http://example.com", "::1", "[]", "-example.com"} {
		t.Run(host, func(t *testing.T) {
			if _, err := New(Config{Frontend: http.NotFoundHandler(), AllowedHosts: []string{host}}); err == nil {
				t.Fatal("invalid host was accepted")
			}
		})
	}
	for _, prefix := range []string{"/", "/api/../private", "/api?test", "/api#test", "/api%2fprivate", "/api\\private", "/api//private"} {
		if _, err := New(Config{Frontend: http.NotFoundHandler(), APIPrefix: prefix}); err == nil {
			t.Errorf("invalid API prefix %q was accepted", prefix)
		}
	}
	for _, origin := range []string{"https://example.com?", "https://example.com#", "https://example.com/", "https://*.example.com", "https://example.com:99999", "null"} {
		if _, err := New(Config{Frontend: http.NotFoundHandler(), AllowedOrigins: []string{origin}}); err == nil {
			t.Errorf("invalid origin %q was accepted", origin)
		}
	}
}

func TestGatewayPublicHostReplacementPreservesLocalAndOwnsScheme(t *testing.T) {
	backend := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.Header.Get("X-Forwarded-Proto"))
	}))
	g := startTestGateway(t, Config{Backend: targetForServer(backend), RouteAllToBackend: true})
	check := func(host, origin string, wanted int, body string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, g.URL()+"/api", nil)
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		g.serveHTTP(w, r)
		if w.Code != wanted || (body != "" && w.Body.String() != body) {
			t.Fatalf("host=%q origin=%q got %d %q", host, origin, w.Code, w.Body.String())
		}
	}
	check(g.Addr(), g.URL(), 200, "http")
	check("127.0.0.2:9999", "", 421, "")
	check("localhost:1", "", 421, "")
	if err := g.SetPublicURL("https://first.example.com"); err != nil {
		t.Fatal(err)
	}
	check("first.example.com", "https://first.example.com:443", 200, "https")
	check("first.example.com", "http://first.example.com", 403, "")
	check(g.Addr(), g.URL(), 200, "http")
	if err := g.SetPublicURL("https://second.example.com"); err != nil {
		t.Fatal(err)
	}
	check("first.example.com", "", 421, "")
	check("second.example.com", "https://second.example.com", 200, "https")
	if err := g.SetPublicURL(""); err != nil {
		t.Fatal(err)
	}
	check("second.example.com", "", 421, "")
	if err := g.AddAllowedHost("configured.example.com"); err != nil {
		t.Fatal(err)
	}
	check(g.Addr(), g.URL(), 200, "http")
	if err := g.SetAllowedHosts(nil); err != nil {
		t.Fatal(err)
	}
	check("configured.example.com", "", 421, "")
	check(g.Addr(), g.URL(), 200, "http")
}

func TestGatewaySanitizesHeadersAndOwnsCORSForBothProxies(t *testing.T) {
	upstream := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name := range r.Header {
			lower := strings.ToLower(name)
			if lower == "forwarded" || lower == "x-real-ip" || lower == "true-client-ip" || strings.HasPrefix(lower, "cf-") || strings.HasPrefix(lower, "x-forwarded-") && lower != "x-forwarded-host" && lower != "x-forwarded-proto" {
				t.Errorf("untrusted proxy header reached upstream: %s", name)
			}
		}
		if r.Header.Get("Authorization") != "Bearer application-token" || r.Header.Get("Cookie") != "session=application" {
			t.Error("application authentication was not preserved")
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Set-Cookie", "session=result; HttpOnly")
		w.WriteHeader(http.StatusTeapot)
		fmt.Fprint(w, r.Method)
	}))
	target := targetForServer(upstream)
	g := startTestGateway(t, Config{Backend: target, FrontendTarget: &target, AllowedOrigins: []string{"https://UI.example.com:443"}})
	for _, path := range []string{"/api/teapot", "/frontend"} {
		for _, origin := range []string{"", "https://ui.example.com"} {
			r := httptest.NewRequest(http.MethodOptions, g.URL()+path, nil)
			for _, key := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Prefix", "CF-Access-Jwt-Assertion", "CF-Connecting-IP", "CF-Pseudo-IPv4", "X-Real-IP", "True-Client-IP"} {
				r.Header.Set(key, "untrusted")
			}
			r.Header.Set("Authorization", "Bearer application-token")
			r.Header.Set("Cookie", "session=application")
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
			w := httptest.NewRecorder()
			g.serveHTTP(w, r)
			if w.Code != http.StatusTeapot || w.Body.String() != "OPTIONS" || w.Header().Get("Set-Cookie") != "session=result; HttpOnly" {
				t.Fatalf("application response changed: %d %q %v", w.Code, w.Body.String(), w.Header())
			}
			if w.Header().Get("Access-Control-Allow-Origin") != origin || w.Header().Get("Access-Control-Allow-Credentials") != "" {
				t.Fatalf("upstream bypassed gateway CORS: %v", w.Header())
			}
		}
	}
}

func TestGatewayAvailabilityPreventsReusedPortRouting(t *testing.T) {
	var requests atomic.Int32
	upstream := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, "unrelated process")
	}))
	target := targetForServer(upstream)
	var g *Gateway
	available := func() bool {
		_ = g.Addr() // The callback may take gateway locks through other APIs.
		return false
	}
	g = startTestGateway(t, Config{Backend: target, FrontendTarget: &target, BackendAvailable: available, FrontendAvailable: available})
	for _, path := range []string{"/api/test", "/frontend"} {
		w := httptest.NewRecorder()
		g.serveHTTP(w, httptest.NewRequest(http.MethodGet, g.URL()+path, nil))
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("unavailable service returned %d", w.Code)
		}
	}
	if requests.Load() != 0 {
		t.Fatal("unavailable run reached a reused upstream port")
	}
	upstream.Close()
	g = startTestGateway(t, Config{Backend: target, FrontendTarget: &target})
	for _, path := range []string{"/api/test", "/frontend"} {
		w := httptest.NewRecorder()
		g.serveHTTP(w, httptest.NewRequest(http.MethodGet, g.URL()+path, nil))
		if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "127.0.0.1") {
			t.Fatalf("unavailable backend error leaked details: %d %q", w.Code, w.Body.String())
		}
	}
}

func TestGatewayBoundsUnknownLengthBodiesOnBothRoutes(t *testing.T) {
	upstream := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		read, _ := io.Copy(io.Discard, r.Body)
		if read > 8 {
			t.Errorf("upstream read %d bytes beyond the gateway limit", read)
		}
	}))
	target := targetForServer(upstream)
	g := startTestGateway(t, Config{Backend: target, FrontendTarget: &target, MaxBodyBytes: 8})
	for _, path := range []string{"/api/upload", "/upload"} {
		r := httptest.NewRequest(http.MethodPost, g.URL()+path, strings.NewReader(strings.Repeat("x", 1024)))
		r.ContentLength = -1
		w := httptest.NewRecorder()
		g.serveHTTP(w, r)
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversized chunked %s returned %d %q", path, w.Code, w.Body.String())
		}
	}
}

func TestGatewayStreamsSSEBeforeUpstreamCompletion(t *testing.T) {
	release := make(chan struct{})
	upstream := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	g := startTestGateway(t, Config{Backend: targetForServer(upstream)})
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, http.MethodGet, g.URL()+"/api/events", nil)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "data: first\n" {
		t.Fatalf("first event was buffered: %q %v", line, err)
	}
}

func TestGatewayWebSocketOriginsTrackingAndStop(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	upstream := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			kind, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if err := conn.WriteMessage(kind, data); err != nil {
				return
			}
		}
	}))
	target := targetForServer(upstream)
	g := startTestGateway(t, Config{Backend: target, FrontendTarget: &target})
	for _, path := range []string{"/api/ws", "/hmr"} {
		wsURL := "ws://" + g.Addr() + path
		conn, resp, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {"https://evil.example.com"}})
		if conn != nil {
			conn.Close()
		}
		if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("cross-origin websocket accepted on %s: %v", path, err)
		}
		resp.Body.Close()
		conn, _, err = websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {g.URL()}})
		if err != nil {
			t.Fatal(err)
		}
		conn.SetReadDeadline(time.Now().Add(time.Second))
		if err := conn.WriteMessage(websocket.TextMessage, []byte("echo")); err != nil {
			t.Fatal(err)
		}
		_, data, err := conn.ReadMessage()
		if err != nil || string(data) != "echo" {
			t.Fatalf("websocket proxy failed: %q %v", data, err)
		}
		conn.Close()
		eventually(t, func() bool { return connectionCount(g) == 0 })
	}
	conn, _, err := websocket.DefaultDialer.Dial("ws://"+g.Addr()+"/api/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := g.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("stop did not close upgraded client")
	}
	if connectionCount(g) != 0 {
		t.Fatal("closed upgraded connection remained tracked")
	}
	listener, err := net.Listen("tcp", g.Addr())
	if err != nil {
		t.Fatalf("gateway listener was not released: %v", err)
	}
	listener.Close()
}

func TestGatewayBoundsIdleConnectionsAndRecoversAdmission(t *testing.T) {
	g := startTestGateway(t, Config{Frontend: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }), MaxConcurrent: 1})
	first, err := net.DialTimeout("tcp", g.Addr(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	eventually(t, func() bool { return connectionCount(g) == 1 })
	second, err := net.DialTimeout("tcp", g.Addr(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	second.SetReadDeadline(time.Now().Add(time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(second), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("excess connection was not rejected: %d", resp.StatusCode)
	}
	first.Close()
	eventually(t, func() bool { return connectionCount(g) == 0 })
	client := &http.Client{Timeout: time.Second}
	resp, err = client.Get(g.URL())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admission did not recover: %d", resp.StatusCode)
	}
}

func TestGatewayStopDeadlineCancelsActiveRequests(t *testing.T) {
	entered, canceled := make(chan struct{}), make(chan struct{})
	upstream := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(canceled)
	}))
	g := startTestGateway(t, Config{Backend: targetForServer(upstream)})
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		client := &http.Client{Timeout: 2 * time.Second}
		resp, err := client.Get(g.URL() + "/api/wait")
		if err == nil {
			resp.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("upstream request did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := g.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stop should reach deadline: %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("forced shutdown did not cancel upstream request")
	}
	<-requestDone
}
