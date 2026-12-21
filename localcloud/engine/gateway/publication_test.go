package gateway

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestGatewayRejectsAmbiguousAPIPrefix(t *testing.T) {
	for _, prefix := range []string{"/api//", "/api /users", "/api\t/users", "/api\n/users", "/api/\x01users"} {
		t.Run(prefix, func(t *testing.T) {
			if _, err := New(Config{Frontend: http.NotFoundHandler(), APIPrefix: prefix}); err == nil {
				t.Fatalf("ambiguous API prefix %q was accepted", prefix)
			}
		})
	}
}

func TestGatewayPublicAPIScopeAndGenerationPreserveLocalSite(t *testing.T) {
	var frontendRequests atomic.Int32
	backend := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.URL.Path+"|"+r.Header.Get("X-Forwarded-Proto"))
	}))
	g := startTestGateway(t, Config{
		Backend: targetForServer(backend),
		Frontend: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			frontendRequests.Add(1)
			fmt.Fprint(w, "frontend")
		}),
		APIPrefix: "v1/api/",
	})
	set := func(rawURL string, scope PublicScope, generation int64) {
		t.Helper()
		if err := g.SetPublicURLForGeneration(PublicURLConfig{URL: rawURL, Scope: scope, Generation: generation}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(host, path, origin string, want int, body string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, g.URL()+path, nil)
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		r.Header.Set("Forwarded", "proto=https;host=attacker.example.com")
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		g.serveHTTP(w, r)
		if w.Code != want || body != "" && w.Body.String() != body {
			t.Fatalf("host=%q path=%q origin=%q: got %d %q, want %d %q", host, path, origin, w.Code, w.Body.String(), want, body)
		}
	}
	set("https://first.example.com", PublicScopeAPI, 1)
	for _, path := range []string{"/", "/dashboard", "/v1/apix", "/v1/api%2fusers", "/v1/api%252fusers", "/v1/api/%2e%2e/private", "/v1/api/%252e%252e/private", "/v1/api//users"} {
		check("first.example.com", path, "", http.StatusNotFound, "")
	}
	if frontendRequests.Load() != 0 {
		t.Fatal("public API host reached the frontend")
	}
	check("first.example.com", "/v1/api", "https://first.example.com:443", 200, "/v1/api|https")
	check("first.example.com", "/v1/api/users", "http://first.example.com", 403, "")
	check(g.Addr(), "/", g.URL(), 200, "frontend")
	check(g.Addr(), "/v1/api", "https://"+g.Addr(), 403, "")
	check(g.Addr(), "/v1/api", g.URL(), 200, "/v1/api|http")
	if err := g.SetPublicURLForGeneration(PublicURLConfig{URL: "https://first.example.com", Scope: PublicScopeSite, Generation: 1}); err == nil {
		t.Fatal("changed scope without a new publication generation")
	}
	set("https://second.example.com", PublicScopeAPI, 1)
	check("first.example.com", "/v1/api", "", 421, "")
	check("second.example.com", "/", "", 404, "")
	set("https://site.example.com", PublicScopeSite, 2)
	check("second.example.com", "/v1/api", "", 421, "")
	check("site.example.com", "/", "https://site.example.com", 200, "frontend")
	if g.RevokePublicURL(1) {
		t.Fatal("stale generation revoked current publication")
	}
	if !g.RevokePublicURL(2) {
		t.Fatal("current publication was not revoked")
	}
	check("site.example.com", "/", "", 421, "")
	check(g.Addr(), "/", g.URL(), 200, "frontend")
	for _, generation := range []int64{0, 1, 2} {
		if err := g.SetPublicURLForGeneration(PublicURLConfig{URL: "https://stale.example.com", Scope: PublicScopeSite, Generation: generation}); err == nil {
			t.Fatalf("revoked/stale generation %d resurrected publication", generation)
		}
	}
	set("https://next.example.com", PublicScopeSite, 3)
}

func TestGatewayPublicAPIScopeRejectsPreflightBeforeFrontend(t *testing.T) {
	backend := newIPv4Backend(t, http.NotFoundHandler())
	g := startTestGateway(t, Config{Backend: targetForServer(backend), Frontend: http.NotFoundHandler(), AllowedOrigins: []string{"https://frontend.example.com"}})
	if err := g.SetPublicURLForGeneration(PublicURLConfig{URL: "https://api.example.com", Scope: PublicScopeAPI, Generation: 1}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/apix", "/api/users"} {
		r := httptest.NewRequest(http.MethodOptions, g.URL()+path, nil)
		r.Host = "api.example.com"
		r.Header.Set("Origin", "https://frontend.example.com")
		r.Header.Set("Access-Control-Request-Method", http.MethodPost)
		w := httptest.NewRecorder()
		g.serveHTTP(w, r)
		want := http.StatusNotFound
		if path == "/api/users" {
			want = http.StatusNoContent
		}
		if w.Code != want {
			t.Fatalf("public API preflight %s = %d, want %d", path, w.Code, want)
		}
	}
}

func TestGatewayDeploymentOriginsFollowPublicationAndOperation(t *testing.T) {
	upstream := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") }))
	target := targetForServer(upstream)
	g := startTestGateway(t, Config{Backend: target, FrontendTarget: &target, AllowedOrigins: []string{"https://configured.example.com"}, AllowCredentials: true})
	set := func(host string, generation int64) {
		t.Helper()
		if err := g.SetPublicURLForGeneration(PublicURLConfig{URL: "https://" + host, Scope: PublicScopeSite, Generation: generation}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(origin string, want int) {
		t.Helper()
		for _, path := range []string{"/api/users", "/frontend"} {
			r := httptest.NewRequest(http.MethodGet, g.URL()+path, nil)
			r.Header.Set("Origin", origin)
			w := httptest.NewRecorder()
			g.serveHTTP(w, r)
			if w.Code != want {
				t.Fatalf("%s origin %s = %d, want %d", path, origin, w.Code, want)
			}
			if want == 200 && (w.Header().Get("Access-Control-Allow-Origin") != origin || w.Header().Get("Access-Control-Allow-Credentials") != "true") {
				t.Fatalf("runtime CORS headers missing: %v", w.Header())
			}
		}
	}
	register := func(operation, origin string) {
		t.Helper()
		if err := g.RegisterDeploymentOrigin(1, operation, origin); err != nil {
			t.Fatal(err)
		}
	}
	set("api.example.com", 1)
	check("https://configured.example.com", 200)
	register("first", "https://first.vercel.app")
	if err := g.CompleteDeploymentOrigin(1, "first"); err != nil {
		t.Fatal(err)
	}
	register("candidate", "https://candidate.vercel.app")
	check("https://first.vercel.app", 200)
	check("https://candidate.vercel.app", 200)
	check("https://other.vercel.app", 403)
	if err := g.RegisterDeploymentOrigin(1, "other", "https://other.vercel.app"); err == nil {
		t.Fatal("second concurrent candidate was accepted")
	}
	if err := g.RegisterDeploymentOrigin(1, "candidate", "https://changed.vercel.app"); err == nil {
		t.Fatal("candidate origin changed within its operation")
	}
	if g.RemoveDeploymentOrigin(1, "other") {
		t.Fatal("unrelated operation removed the candidate")
	}
	if !g.RemoveDeploymentOrigin(1, "candidate") {
		t.Fatal("candidate cancellation did not revoke its origin")
	}
	check("https://candidate.vercel.app", 403)
	check("https://first.vercel.app", 200)
	register("replacement", "https://replacement.vercel.app")
	if err := g.CompleteDeploymentOrigin(1, "candidate"); err == nil {
		t.Fatal("stale operation completed a newer candidate")
	}
	if err := g.CompleteDeploymentOrigin(1, "replacement"); err != nil {
		t.Fatal(err)
	}
	check("https://first.vercel.app", 403)
	check("https://replacement.vercel.app", 200)
	set("changed.example.com", 1)
	check("https://replacement.vercel.app", 403)
	register("after-reconnect", "https://after.vercel.app")
	set("next.example.com", 2)
	check("https://after.vercel.app", 403)
	if err := g.RegisterDeploymentOrigin(1, "stale", "https://stale.vercel.app"); err == nil {
		t.Fatal("stale publication registered a runtime origin")
	}
	if err := g.RegisterDeploymentOrigin(2, "current", "https://current.vercel.app"); err != nil {
		t.Fatal(err)
	}
	if g.RemoveDeploymentOrigin(1, "current") {
		t.Fatal("stale publication removed the current candidate")
	}
	g.RevokePublicURL(2)
	check("https://current.vercel.app", 403)
	check("https://configured.example.com", 200)
	if err := g.RegisterDeploymentOrigin(2, "current", "https://current.vercel.app"); err == nil {
		t.Fatal("revoked publication admitted runtime origins")
	}
	set("last.example.com", 3)
	if err := g.RegisterDeploymentOrigin(3, "last", "https://last.vercel.app"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := g.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := g.RegisterDeploymentOrigin(3, "late", "https://late.vercel.app"); err == nil {
		t.Fatal("stopped gateway admitted runtime origins")
	}
}

func TestGatewayDeploymentOriginValidation(t *testing.T) {
	g := startTestGateway(t, Config{Frontend: http.NotFoundHandler()})
	if err := g.SetPublicURLForGeneration(PublicURLConfig{URL: "https://site.example.com", Scope: PublicScopeSite, Generation: 1}); err != nil {
		t.Fatal(err)
	}
	for _, origin := range []string{"*", "https://*.vercel.app", "null", "http://preview.vercel.app", "https://preview.vercel.app/", "https://user:pass@preview.vercel.app", "https://preview.vercel.app?secret=x", "https://preview.vercel.app#fragment"} {
		if err := g.RegisterDeploymentOrigin(1, "candidate", origin); err == nil {
			t.Errorf("invalid deployment origin %q was accepted", origin)
		}
	}
	if err := g.RegisterDeploymentOrigin(1, "", "https://preview.vercel.app"); err == nil {
		t.Fatal("missing operation identity was accepted")
	}
}

func TestGatewayRetiresOnlyMatchingSuccessfulDeploymentOrigin(t *testing.T) {
	g := startTestGateway(t, Config{Frontend: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") })})
	if err := g.SetPublicURLForGeneration(PublicURLConfig{URL: "https://site.example.com", Scope: PublicScopeSite, Generation: 1}); err != nil {
		t.Fatal(err)
	}
	if err := g.RegisterDeploymentOrigin(1, "previous", "https://previous.vercel.app"); err != nil {
		t.Fatal(err)
	}
	if err := g.CompleteDeploymentOrigin(1, "previous"); err != nil {
		t.Fatal(err)
	}
	if err := g.RegisterDeploymentOrigin(1, "candidate", "https://candidate.vercel.app"); err != nil {
		t.Fatal(err)
	}
	if g.RetireDeploymentOrigin(2, "previous") || g.RetireDeploymentOrigin(1, "unrelated") || g.RetireDeploymentOrigin(1, "candidate") {
		t.Fatal("stale or candidate operation retired the successful deployment")
	}
	if !g.RetireDeploymentOrigin(1, "previous") {
		t.Fatal("superseded deployment origin was not retired")
	}
	for origin, want := range map[string]int{"https://previous.vercel.app": 403, "https://candidate.vercel.app": 200} {
		r := httptest.NewRequest(http.MethodGet, g.URL()+"/", nil)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		g.serveHTTP(w, r)
		if w.Code != want {
			t.Fatalf("origin %s status=%d, want %d", origin, w.Code, want)
		}
	}
	if g.RetireDeploymentOrigin(1, "previous") {
		t.Fatal("repeated retirement reported another origin removed")
	}
}

func TestGatewayPublicWebSocketOriginsOnBothRoutes(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	upstream := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		kind, data, err := conn.ReadMessage()
		if err == nil {
			_ = conn.WriteMessage(kind, data)
		}
	}))
	target := targetForServer(upstream)
	g := startTestGateway(t, Config{Backend: target, FrontendTarget: &target})
	if err := g.SetPublicURLForGeneration(PublicURLConfig{URL: "https://site.example.com", Scope: PublicScopeSite, Generation: 1}); err != nil {
		t.Fatal(err)
	}
	if err := g.RegisterDeploymentOrigin(1, "candidate", "https://candidate.vercel.app"); err != nil {
		t.Fatal(err)
	}
	check := func(path, origin string, want int) {
		t.Helper()
		dialer := websocket.Dialer{HandshakeTimeout: time.Second}
		conn, resp, err := dialer.Dial("ws://"+g.Addr()+path, http.Header{"Host": {"site.example.com"}, "Origin": {origin}, "X-Forwarded-Proto": {"https"}})
		if resp != nil {
			defer resp.Body.Close()
		}
		if want != http.StatusSwitchingProtocols {
			if conn != nil {
				conn.Close()
			}
			if err == nil || resp == nil || resp.StatusCode != want {
				t.Fatalf("%s origin=%s returned %v %v; want %d", path, origin, resp, err, want)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		if err := conn.WriteMessage(websocket.TextMessage, []byte("echo")); err != nil {
			t.Fatal(err)
		}
		_, data, err := conn.ReadMessage()
		if err != nil || string(data) != "echo" {
			t.Fatalf("websocket response = %q, %v", data, err)
		}
	}
	for _, path := range []string{"/api/ws", "/hmr"} {
		check(path, "https://site.example.com", 101)
		check(path, "http://site.example.com", 403)
		check(path, "https://candidate.vercel.app", 101)
		check(path, "https://other.vercel.app", 403)
	}
	g.RemoveDeploymentOrigin(1, "candidate")
	for _, path := range []string{"/api/ws", "/hmr"} {
		check(path, "https://candidate.vercel.app", 403)
	}
	if err := g.SetPublicURLForGeneration(PublicURLConfig{URL: "https://site.example.com", Scope: PublicScopeAPI, Generation: 2}); err != nil {
		t.Fatal(err)
	}
	check("/api/ws", "https://site.example.com", 101)
	check("/hmr", "https://site.example.com", 404)
}

func TestGatewayPublicScopeRetainsPrefixStripPolicy(t *testing.T) {
	backend := newIPv4Backend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.URL.Path) }))
	for _, strip := range []bool{false, true} {
		g := startTestGateway(t, Config{Backend: targetForServer(backend), APIPrefix: "api/v1/", StripAPIPrefix: strip})
		if err := g.SetPublicURLForGeneration(PublicURLConfig{URL: "https://api.example.com", Scope: PublicScopeAPI, Generation: 1}); err != nil {
			t.Fatal(err)
		}
		r, _ := http.NewRequest(http.MethodGet, g.URL()+"/api/v1/users", nil)
		r.Host = "api.example.com"
		resp, err := (&http.Client{Timeout: time.Second}).Do(r)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		want := "/api/v1/users"
		if strip {
			want = "/users"
		}
		if err != nil || resp.StatusCode != 200 || strings.TrimSpace(string(body)) != want {
			t.Fatalf("strip=%v: got %d %q %v", strip, resp.StatusCode, body, err)
		}
	}
}

func TestGatewayPublicationUpdatesDoNotExposeLocalFrontend(t *testing.T) {
	backend := newIPv4Backend(t, http.NotFoundHandler())
	frontend := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "local frontend") })
	g := startTestGateway(t, Config{Backend: targetForServer(backend), Frontend: frontend})
	var workers sync.WaitGroup
	workers.Add(3)
	go func() {
		defer workers.Done()
		for generation := int64(1); generation <= 100; generation++ {
			cfg := PublicURLConfig{URL: "https://api.example.com", Scope: PublicScopeAPI, Generation: generation}
			if generation%2 == 0 {
				cfg.URL, cfg.Scope = "https://site.example.com", PublicScopeSite
			}
			if err := g.SetPublicURLForGeneration(cfg); err != nil {
				t.Error(err)
			}
			if err := g.RegisterDeploymentOrigin(generation, "candidate", "https://preview.vercel.app"); err != nil {
				t.Error(err)
			}
			if err := g.CompleteDeploymentOrigin(generation, "candidate"); err != nil {
				t.Error(err)
			}
		}
	}()
	go func() {
		defer workers.Done()
		for i := 0; i < 200; i++ {
			r := httptest.NewRequest(http.MethodGet, g.URL()+"/frontend", nil)
			r.Host = "api.example.com"
			w := httptest.NewRecorder()
			g.serveHTTP(w, r)
			if w.Code != http.StatusNotFound && w.Code != http.StatusMisdirectedRequest {
				t.Errorf("publication replacement exposed frontend: %d %q", w.Code, w.Body.String())
			}
		}
	}()
	go func() {
		defer workers.Done()
		for i := 0; i < 100; i++ {
			if err := g.SetFrontendHandler(frontend, nil); err != nil {
				t.Error(err)
			}
			r := httptest.NewRequest(http.MethodGet, g.URL()+"/frontend", nil)
			r.Header.Set("Origin", "https://preview.vercel.app")
			w := httptest.NewRecorder()
			g.serveHTTP(w, r)
			if w.Code != http.StatusOK && w.Code != http.StatusForbidden {
				t.Errorf("local route lost during publication replacement: %d", w.Code)
			}
		}
	}()
	workers.Wait()
}
