package projects

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func publicHealthProjectFixture(t *testing.T, external bool) (string, int64) {
	t.Helper()
	ResetForTesting(t.TempDir())
	root := t.TempDir()
	health := HealthConfig{Path: "/health", ExpectedStatus: http.StatusNoContent}
	cfg := ProjectConfig{
		Run: testConfig(3101, 512), Health: health,
		Publishing: PublishingConfig{Mode: PublishingModeTemporary, Target: PublicationTargetAPI},
		Services:   []ServiceConfig{v2Service("backend", ServiceRoleBackend, root, 3101)},
		BackendEndpoint: &BackendEndpointConfig{
			Mode: EndpointModeTunnel, GatewayMode: GatewayModeDirect,
		},
	}
	cfg.Run.ProjectPath = root
	cfg.Services[0].Health = health
	if external {
		cfg.Services = []ServiceConfig{v2Service("frontend", ServiceRoleFrontend, root, 3101)}
		cfg.Publishing.Mode = PublishingModeOff
		cfg.BackendEndpoint = &BackendEndpointConfig{Mode: EndpointModeExternal, EndpointURL: "https://api.example.com/v1"}
	}
	id, err := RegisterProjectWithConfig(testScan("public-health"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := StopApplication(id); err != nil {
			t.Error(err)
			return
		}
		if err := UnregisterProject(id); err != nil {
			t.Error(err)
		}
	})
	registry.mu.Lock()
	p := registry.projects[id]
	p.EndpointGeneration = 3
	p.PublicHealth = PublicBackendHealth{Status: "unknown"}
	if !external {
		p.RunID = "application-run"
		p.Status, p.ProcessStatus, p.HealthStatus = StatusRunning, "running", "healthy"
		p.TunnelURL, p.TunnelStatus, p.PublishingStatus = "https://api.example.com", "CONNECTED", "connected"
		p.PublicationGeneration = 11
		ctx, cancel := context.WithCancel(p.Ctx)
		p.serviceRuns = map[string]*managedService{
			"backend": {config: p.Config.Services[0], runID: "backend-run-1", ctx: ctx, cancel: cancel, status: "running", health: "healthy"},
		}
	}
	revision := p.ConfigRevision
	registry.mu.Unlock()
	return id, revision
}

func TestCheckPublicBackendExternalHealthDoesNotCreateLocalProcess(t *testing.T) {
	id, revision := publicHealthProjectFixture(t, true)
	_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			t.Errorf("external health path was appended to the backend base: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	before, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	result, err := checkPublicBackend(context.Background(), id, revision, network)
	if err != nil || result.Status != "healthy" || result.URL != "https://api.example.com/v1" {
		t.Fatalf("external public health failed: %+v, %v", result, err)
	}
	after, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if after.PublicHealth != result || after.BackendEndpointURL != result.URL {
		t.Fatalf("verified external endpoint was not attached: %+v", after.PublicHealth)
	}
	if after.Status != before.Status || after.ProcessStatus != before.ProcessStatus || after.HealthStatus != before.HealthStatus || after.Running != nil || len(after.serviceRuns) != 0 || after.RunID != before.RunID {
		t.Fatalf("external health changed local process state: status=%s process=%s health=%s runs=%d", after.Status, after.ProcessStatus, after.HealthStatus, len(after.serviceRuns))
	}
	resolution, err := ResolveApplicationEndpoints(id)
	if err != nil || resolution.LocalHealth != "unknown" || resolution.BackendServiceID != "" || resolution.PublicHealth.Status != "healthy" || resolution.PublicBackendBase != result.URL {
		t.Fatalf("external resolution confused public and local health: %+v, %v", resolution, err)
	}
}

func TestCheckPublicBackendFailureRevokesVerifiedEndpoint(t *testing.T) {
	for _, external := range []bool{false, true} {
		name := "managed"
		if external {
			name = "external"
		}
		t.Run(name, func(t *testing.T) {
			id, revision := publicHealthProjectFixture(t, external)
			var status atomic.Int32
			status.Store(http.StatusNoContent)
			_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(int(status.Load()))
			}))
			if _, err := checkPublicBackend(context.Background(), id, revision, network); err != nil {
				t.Fatal(err)
			}
			before, err := SnapshotProject(id)
			if err != nil {
				t.Fatal(err)
			}
			if before.BackendEndpointURL == "" || before.PublicHealth.Status != "healthy" {
				t.Fatal("initial successful probe did not verify the backend")
			}
			status.Store(http.StatusServiceUnavailable)
			result, err := checkPublicBackend(context.Background(), id, revision, network)
			if err == nil || result.Status != "unhealthy" || result.HTTPStatus != http.StatusServiceUnavailable || result.URL != "" {
				t.Fatalf("failed health request became verified: %+v, %v", result, err)
			}
			after, err := SnapshotProject(id)
			if err != nil {
				t.Fatal(err)
			}
			if after.PublicHealth != result || after.BackendEndpointURL != "" || after.EndpointGeneration != before.EndpointGeneration+1 {
				t.Fatalf("failed health retained the old endpoint generation: health=%+v URL=%q generation=%d", after.PublicHealth, after.BackendEndpointURL, after.EndpointGeneration)
			}
			if after.ProcessStatus != before.ProcessStatus || after.HealthStatus != before.HealthStatus || after.Status != before.Status || after.RunID != before.RunID || after.ConfigRevision != before.ConfigRevision || after.PublicationGeneration != before.PublicationGeneration {
				t.Fatal("public health failure changed the local run or saved configuration")
			}
			resolution, err := ResolveApplicationEndpoints(id)
			if err != nil || resolution.PublicBackendBase != "" {
				t.Fatalf("resolver retained failed public endpoint: %+v, %v", resolution, err)
			}
		})
	}
}

func TestCheckPublicBackendRejectsLateReplacedServiceRun(t *testing.T) {
	id, revision := publicHealthProjectFixture(t, false)
	requestArrived := make(chan struct{})
	allowResponse := make(chan struct{})
	release := sync.OnceFunc(func() { close(allowResponse) })
	_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestArrived)
		select {
		case <-allowResponse:
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(release)
	before, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		health PublicBackendHealth
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		health, err := checkPublicBackend(context.Background(), id, revision, network)
		done <- outcome{health, err}
	}()
	select {
	case <-requestArrived:
	case result := <-done:
		t.Fatalf("health check stopped before reaching TLS fixture: %+v, %v", result.health, result.err)
	case <-time.After(2 * time.Second):
		t.Fatal("health check did not reach TLS fixture")
	}
	registry.mu.Lock()
	p := registry.projects[id]
	previous := p.serviceRuns["backend"]
	ctx, cancel := context.WithCancel(p.Ctx)
	p.serviceRuns["backend"] = &managedService{
		config: previous.config, runID: "backend-run-2", ctx: ctx, cancel: cancel,
		status: "running", health: "healthy",
	}
	registry.mu.Unlock()
	// Only the service run changed. The application, configuration, endpoint,
	// publication, local address, and healthy status all retain their identity.
	release()
	select {
	case result := <-done:
		if result.err == nil || result.health.Status == "healthy" {
			t.Fatalf("old backend response verified its replacement: %+v, %v", result.health, result.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("health check did not finish after the TLS response")
	}
	after, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if after.PublicHealth != before.PublicHealth || after.BackendEndpointURL != before.BackendEndpointURL || after.Revision != before.Revision || after.RunID != before.RunID || after.ConfigRevision != before.ConfigRevision || after.EndpointGeneration != before.EndpointGeneration || after.PublicationGeneration != before.PublicationGeneration {
		t.Fatalf("late health mutated replacement state: health=%+v URL=%q revision=%d", after.PublicHealth, after.BackendEndpointURL, after.Revision)
	}
}

func TestCheckPublicBackendCancellationPreservesVerifiedEndpoint(t *testing.T) {
	id, revision := publicHealthProjectFixture(t, true)
	requestArrived := make(chan struct{})
	var requests atomic.Int32
	_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		close(requestArrived)
		<-r.Context().Done()
	}))
	if _, err := checkPublicBackend(context.Background(), id, revision, network); err != nil {
		t.Fatal(err)
	}
	before, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := checkPublicBackend(ctx, id, revision, network)
		done <- err
	}()
	select {
	case <-requestArrived:
	case err := <-done:
		t.Fatalf("health check ended before reaching TLS fixture: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("health check did not reach TLS fixture")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled check lost cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled health check did not finish")
	}
	after, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if after.PublicHealth != before.PublicHealth || after.BackendEndpointURL != before.BackendEndpointURL || after.EndpointGeneration != before.EndpointGeneration || after.Revision != before.Revision {
		t.Fatalf("canceled check revoked previously verified endpoint: health=%+v URL=%q generation=%d", after.PublicHealth, after.BackendEndpointURL, after.EndpointGeneration)
	}
}

func TestCheckPublicBackendMapsGatewayHealthBeforeProbing(t *testing.T) {
	for _, tc := range []struct {
		name, path, expectedPath string
		strip, rejected          bool
	}{
		{name: "strip", path: "/ready", expectedPath: "/api/ready", strip: true},
		{name: "preserve", path: "/api/ready", expectedPath: "/api/ready"},
		{name: "outside mount", path: "/ready", rejected: true},
		{name: "mount boundary", path: "/api-other/ready", rejected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, revision := publicHealthProjectFixture(t, false)
			registry.mu.Lock()
			p := registry.projects[id]
			p.Config.BackendEndpoint.GatewayMode = GatewayModeGateway
			p.Config.BackendEndpoint.StripPrefix = tc.strip
			p.Config.Services[0].Health.Path = tc.path
			registry.mu.Unlock()
			var requests atomic.Int32
			_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Path == tc.expectedPath {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				// The frontend's healthy HTML must not verify the backend.
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<html>frontend</html>"))
			}))
			result, err := checkPublicBackend(context.Background(), id, revision, network)
			if tc.rejected {
				if err == nil || requests.Load() != 0 {
					t.Fatalf("unmapped health path reached frontend: %+v, %v; requests=%d", result, err, requests.Load())
				}
				return
			}
			if err != nil || result.Status != "healthy" || requests.Load() != 1 {
				t.Fatalf("mapped health probe failed: %+v, %v; requests=%d", result, err, requests.Load())
			}
			resolved, err := ResolveApplicationEndpoints(id)
			if err != nil || resolved.PublicBackendBase != "https://api.example.com/api" {
				t.Fatalf("verified gateway API base: %+v, %v", resolved, err)
			}
		})
	}
}

func TestPublicationEndpointIgnoresSupersededGeneration(t *testing.T) {
	id, _, _ := deploymentOriginFixture(t, GatewayModeGateway)
	registry.mu.Lock()
	p := registry.projects[id]
	p.RunID, p.ProcessStatus = "same-application-run", "running"
	_, p.publishingCancel = context.WithCancel(p.Ctx)
	oldGeneration := p.PublicationGeneration
	p.PublicationGeneration++
	err := setPublicationEndpointLocked(p, "https://replacement.example.com")
	registry.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	before, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"CONNECTED", "FAILED", "DISCONNECTED"} {
		if updateProjectTunnelForPublication(id, before.RunID, oldGeneration, status, "https://old.example.com") {
			t.Fatalf("old publication callback %s attached to the same application's new publication", status)
		}
	}
	after, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if after.TunnelURL != before.TunnelURL || after.PublicHealth != before.PublicHealth || after.EndpointGeneration != before.EndpointGeneration || after.Revision != before.Revision {
		t.Fatal("old callback changed the replacement endpoint")
	}
	registry.mu.Lock()
	p.publishingCancel()
	p.publishingCancel = nil
	revokePublicationEndpointLocked(p)
	registry.mu.Unlock()
	if updateProjectTunnelForPublication(id, before.RunID, before.PublicationGeneration, "CONNECTED", "https://replacement.example.com") {
		t.Fatal("stopped publication was revived by a late callback")
	}
}

func TestStopPublishingPreservesServices(t *testing.T) {
	id, _ := publicHealthProjectFixture(t, false)
	registry.mu.Lock()
	p := registry.projects[id]
	p.publishingCancel = func() {}
	registry.mu.Unlock()

	err := StopPublishing(id)
	if err != nil {
		t.Fatalf("StopPublishing failed: %v", err)
	}

	snap, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if snap.TunnelStatus != "DISCONNECTED" || snap.TunnelURL != "" || snap.PublishingStatus != "stopped" {
		t.Fatalf("expected stopped publication, got tunnel=%s url=%s pub=%s", snap.TunnelStatus, snap.TunnelURL, snap.PublishingStatus)
	}
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	current := registry.projects[id]
	backendRun := current.serviceRuns["backend"]
	if backendRun == nil || backendRun.status != "running" {
		t.Fatalf("expected backend service to stay running, got %+v", backendRun)
	}
	if current.ProcessStatus != "running" {
		t.Fatalf("expected application process status to stay running, got %s", current.ProcessStatus)
	}
}

func TestWrongFrontendHTMLNeverAcceptedAsBackendHealth(t *testing.T) {
	// Case 1: Gateway strip prefix maps /health to /api/health
	cfg := ProjectConfig{
		Health:     HealthConfig{Path: "/health", ExpectedStatus: http.StatusOK},
		Publishing: PublishingConfig{Target: PublicationTargetAPI},
	}
	resolution := EndpointResolution{
		PublishViaGateway: true,
		StripPrefix:       true,
		APIMount:          "/api",
	}
	resolved, err := publicBackendHealthConfig(cfg, resolution)
	if err != nil {
		t.Fatalf("expected prefix stripping to map health path, got error: %v", err)
	}
	if resolved.Path != "/api/health" {
		t.Fatalf("expected /api/health, got %s", resolved.Path)
	}

	// Case 2: Gateway without strip prefix rejects health path outside mount
	resolutionNoStrip := EndpointResolution{
		PublishViaGateway: true,
		StripPrefix:       false,
		APIMount:          "/api",
	}
	_, err2 := publicBackendHealthConfig(cfg, resolutionNoStrip)
	if err2 == nil {
		t.Fatal("expected rejection of backend health path outside API prefix")
	}
	if !strings.Contains(err2.Error(), "select a backend health path within") {
		t.Fatalf("unexpected error message: %v", err2)
	}
}

func TestSSEUnsupportedOnQuickTunnels(t *testing.T) {
	cfg := ProjectConfig{
		Run:        testConfig(3000, 512),
		Publishing: PublishingConfig{Mode: PublishingModeTemporary, RequiresSSE: true},
	}
	if err := cfg.NormalizeAndValidate(); err == nil {
		t.Fatal("expected Quick Tunnel with RequiresSSE to be rejected")
	} else if !strings.Contains(err.Error(), "SSE is unsupported on Cloudflare Quick Tunnels") {
		t.Fatalf("unexpected error message: %v", err)
	}

	// Named mode with RequiresSSE must succeed validation
	cfgNamed := ProjectConfig{
		Run: testConfig(3000, 512),
		Publishing: PublishingConfig{
			Mode:         PublishingModeNamed,
			RequiresSSE:  true,
			ConnectionID: "conn-123",
			Hostname:     "api.example.com",
		},
	}
	if err := cfgNamed.NormalizeAndValidate(); err != nil {
		t.Fatalf("expected named publishing with RequiresSSE to be valid, got: %v", err)
	}
}
