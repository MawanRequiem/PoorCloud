package projects

import (
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"localcloud/engine/core"
	"localcloud/engine/scanner"
)

// A real child process, not a mocked runner: verifies argv/environment,
// readiness, routing, ownership and process cleanup together.
func TestApplicationHTTPHelper(t *testing.T) {
	if os.Getenv("POORCLOUD_HTTP_HELPER") != "1" {
		return
	}
	if os.Getenv("POORCLOUD_EXIT_EARLY") == "1" {
		os.Exit(3)
	}
	if marker := os.Getenv("POORCLOUD_EXIT_IF_FILE"); marker != "" {
		if _, err := os.Stat(marker); err == nil {
			os.Exit(3)
		}
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if marker := os.Getenv("POORCLOUD_HEALTH_MARKER"); marker != "" {
			if _, err := os.Stat(marker); err != nil {
				w.WriteHeader(503)
				return
			}
		}
		fmt.Fprintf(w, "%s|%s|%s", os.Getenv("POORCLOUD_ROLE"), os.Getenv("VITE_API_URL"), r.URL.Path)
	})
	if err := http.ListenAndServe(net.JoinHostPort(os.Getenv("HOST"), os.Getenv("PORT")), handler); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func applicationFreePort(t *testing.T) int {
	t.Helper()
	if runtime.GOOS != "linux" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		listener.Close()
		return port
	}

	data, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
	if err != nil {
		t.Fatalf("read Linux ephemeral port range: %v", err)
	}
	var first, last int
	if _, err := fmt.Sscanf(string(data), "%d %d", &first, &last); err != nil || first < 1 || last > 65535 || first > last {
		t.Fatalf("invalid Linux ephemeral port range %q", data)
	}
	for range 128 {
		port := 1025 + rand.IntN(65535-1025+1)
		if port >= first && port <= last {
			continue
		}
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			continue
		}
		listener.Close()
		return port
	}
	t.Fatal("could not find a free loopback port outside Linux ephemeral range after 128 attempts")
	return 0
}

func applicationFixture(t *testing.T, pair bool, frontendEnv map[string]string) (string, ProjectConfig) {
	t.Helper()
	storageDir := t.TempDir()
	ResetForTesting(storageDir)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	cfg := ProjectConfig{Health: DefaultHealthConfig(), Publishing: DefaultPublishingConfig()}
	roles := []ServiceRole{ServiceRoleFrontend}
	if pair {
		roles = []ServiceRole{ServiceRoleBackend, ServiceRoleFrontend}
	}
	for _, role := range roles {
		env := map[string]string{"POORCLOUD_HTTP_HELPER": "1", "POORCLOUD_ROLE": string(role)}
		if role == ServiceRoleFrontend {
			for k, v := range frontendEnv {
				env[k] = v
			}
		}
		port := applicationFreePort(t)
		if len(cfg.Services) > 0 {
			for port == cfg.Services[0].Port {
				port = applicationFreePort(t)
			}
		}
		cfg.Services = append(cfg.Services, ServiceConfig{
			ServiceID: string(role), Role: role, RootDir: root, RuntimeKind: RuntimeKindNative, Runtime: ServiceRuntimeCustom,
			DevCommand: &StructuredCommand{Executable: executable, Args: []string{"-test.run=^TestApplicationHTTPHelper$"}},
			Port:       port, BindAddress: "127.0.0.1", Health: HealthConfig{Path: "/health", ExpectedStatus: 200, StartupSeconds: 5},
			MemoryMB: 2048, CPUCores: 1, EnvBindings: env,
		})
	}
	cfg.Run.Port, cfg.Run.ProjectPath = cfg.Services[0].Port, root
	id, err := RegisterApplicationWithConfig(&scanner.ApplicationScanResult{Name: "integration", RootDir: root}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		removed := make(chan error, 1)
		go func() { removed <- RemoveProject(id) }()
		select {
		case err := <-removed:
			if err != nil && err.Error() != fmt.Sprintf("project %s not found", id) {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("project cleanup timed out")
		}
	})
	registered, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	return registered.ProjectID, registered.Config
}

func applicationGET(t *testing.T, target string, wantStatus int) string {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	resp, err := client.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != wantStatus {
		t.Fatalf("GET %s: status %d, want %d: %s", target, resp.StatusCode, wantStatus, body)
	}
	return string(body)
}

func applicationState(t *testing.T, id string) ProjectState {
	t.Helper()
	for _, p := range ListProjects() {
		if p.ProjectID == id {
			return p
		}
	}
	t.Fatal("project missing")
	return ProjectState{}
}

func TestRecoveryRetryKeepsSiblingAndHonorsStop(t *testing.T) {
	id, _ := applicationFixture(t, true, nil)
	retryErrors := make(chan any, 3)
	if err := StartApplication(id, ApplicationCallbacks{RecoveryRetryLimit: 3, OnLifecycle: func(_, _, event string, data map[string]interface{}) {
		if event == "service-retry-failed" {
			retryErrors <- data["reason"]
		}
	}}); err != nil {
		t.Fatal(err)
	}
	before := applicationState(t, id)
	backend, frontend := before.Services[0], before.Services[1]
	child, err := os.FindProcess(frontend.PID)
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Kill(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		state := applicationState(t, id)
		if state.Services[0].RunID != backend.RunID {
			t.Fatal("retry replaced healthy sibling")
		}
		if state.Services[1].RunID != frontend.RunID && state.Services[1].Health == "healthy" {
			break
		}
		select {
		case reason := <-retryErrors:
			t.Fatalf("service retry failed: %v", reason)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("failed service was not recovered: %+v", state.Services)
		}
		time.Sleep(25 * time.Millisecond)
	}
	child, err = os.FindProcess(applicationState(t, id).Services[1].PID)
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Kill(); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for applicationState(t, id).Services[1].Status != "failed" {
		if time.Now().After(deadline) {
			t.Fatal("second failure not observed")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := StopService(id, frontend.ServiceID); err != nil {
		t.Fatal(err)
	}
	stopped := applicationState(t, id).Services[1]
	time.Sleep(1100 * time.Millisecond)
	after := applicationState(t, id)
	if after.Services[1].RunID != stopped.RunID || after.Services[1].Status != "stopped" || after.Services[0].RunID != backend.RunID {
		t.Fatal("intentional stop did not remain isolated")
	}
}

func TestRecoveryRestartsUnhealthyService(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "healthy")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	id, _ := applicationFixture(t, true, map[string]string{"POORCLOUD_HEALTH_MARKER": marker})
	started := make(chan struct{}, 1)
	cb := ApplicationCallbacks{RecoveryRetryLimit: 3, healthInterval: 25 * time.Millisecond,
		OnLifecycle: func(_, serviceID, event string, _ map[string]interface{}) {
			if serviceID == "frontend" && event == "service-health-retry" {
				select {
				case started <- struct{}{}:
				default:
				}
			}
		},
	}
	if err := StartApplication(id, cb); err != nil {
		t.Fatal(err)
	}
	before := applicationState(t, id)
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("repeated unhealthy responses did not trigger recovery")
	}
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		state := applicationState(t, id)
		if state.Services[0].RunID != before.Services[0].RunID {
			t.Fatal("health recovery replaced healthy backend")
		}
		if state.Services[1].RunID != before.Services[1].RunID && state.Services[1].Health == "healthy" {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatalf("unhealthy service did not recover: %+v", state.Services)
		}
	}
}

func TestRecoveryRetriesFailedRespawn(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "fail-respawn")
	id, _ := applicationFixture(t, true, map[string]string{"POORCLOUD_EXIT_IF_FILE": marker})
	failed := make(chan struct{}, 1)
	cb := ApplicationCallbacks{RecoveryRetryLimit: 3, OnLifecycle: func(_, _, event string, _ map[string]interface{}) {
		if event == "service-retry-failed" {
			select {
			case failed <- struct{}{}:
			default:
			}
		}
	}}
	if err := StartApplication(id, cb); err != nil {
		t.Fatal(err)
	}
	before := applicationState(t, id)
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	child, err := os.FindProcess(before.Services[1].PID)
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-failed:
	case <-time.After(5 * time.Second):
		t.Fatal("first retry did not fail")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		state := applicationState(t, id)
		if state.Services[1].Health == "healthy" {
			if state.Services[0].RunID != before.Services[0].RunID || state.Services[1].RunID == before.Services[1].RunID {
				t.Fatalf("retry changed wrong run: %+v", state.Services)
			}
			return
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatalf("failed respawn was not retried: %+v", state.Services)
		}
	}
}

func TestApplicationLocalPairLifecycleAndServiceRestart(t *testing.T) {
	id, cfg := applicationFixture(t, true, nil)
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	state := applicationState(t, id)
	if state.ProcessStatus != "running" || state.HealthStatus != "healthy" || state.GatewayURL == "" {
		t.Fatalf("not ready: %+v", state)
	}
	if state.TunnelURL != "" || state.TunnelStatus != "DISCONNECTED" {
		t.Fatal("local-only run attempted publication")
	}
	if body := applicationGET(t, state.GatewayURL+"/", 200); body != "frontend|/api|/" {
		t.Fatalf("frontend endpoint binding: %s", body)
	}
	if body := applicationGET(t, state.GatewayURL+"/api/check", 200); body != "backend||/api/check" {
		t.Fatalf("API routing: %s", body)
	}
	if err := StartApplication(id, ApplicationCallbacks{}); err == nil {
		t.Fatal("duplicate application start accepted")
	}
	if err := StartService(id, "does-not-exist", ApplicationCallbacks{}); err == nil {
		t.Fatal("unknown service accepted")
	}
	before := state.Services
	if err := StopService(id, "backend"); err != nil {
		t.Fatal(err)
	}
	applicationGET(t, state.GatewayURL+"/api/check", 503)
	applicationGET(t, state.GatewayURL+"/", 200)
	if applicationState(t, id).ProcessStatus != "partial" {
		t.Fatal("stopping BE must preserve FE and mark application partial")
	}
	// Even if another process reuses the stopped port, the gateway must refuse it.
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.Services[0].Port))
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "unrelated") })}
	go server.Serve(listener)
	applicationGET(t, state.GatewayURL+"/api/check", 503)
	server.Close()
	if err := StartService(id, "backend", ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	after := applicationState(t, id)
	if after.ProcessStatus != "running" {
		t.Fatalf("restart did not recover: %+v", after)
	}
	for _, old := range before {
		for _, current := range after.Services {
			if old.ServiceID == current.ServiceID {
				if old.ServiceID == "backend" && old.RunID == current.RunID {
					t.Fatal("restarted service retained old run identity")
				}
				if old.ServiceID == "frontend" && old.RunID != current.RunID {
					t.Fatal("backend restart restarted frontend")
				}
			}
		}
	}
	applicationGET(t, state.GatewayURL+"/api/check", 200)
	if err := StopProject(id); err != nil {
		t.Fatal(err)
	}
	if err := StopProject(id); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{strings.TrimPrefix(state.GatewayURL, "http://"), fmt.Sprintf("127.0.0.1:%d", cfg.Services[0].Port), fmt.Sprintf("127.0.0.1:%d", cfg.Services[1].Port)} {
		conn, err := net.DialTimeout("tcp", address, 200*time.Millisecond)
		if err == nil {
			conn.Close()
			t.Fatalf("listener leaked after stop: %s", address)
		}
	}
	if state := applicationState(t, id); state.ProcessStatus != "stopped" || state.GatewayURL != "" {
		t.Fatalf("stop state: %+v", state)
	}
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatalf("restart after stop: %v", err)
	}
}

func TestApplicationFrontendFailurePreservesBackendAndCanRetry(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "healthy")
	id, _ := applicationFixture(t, true, map[string]string{"POORCLOUD_HEALTH_MARKER": marker})
	if err := StartApplication(id, ApplicationCallbacks{}); err == nil {
		t.Fatal("unhealthy frontend accepted")
	}
	state := applicationState(t, id)
	if state.ProcessStatus != "partial" {
		t.Fatalf("expected partial application: %+v", state)
	}
	applicationGET(t, state.GatewayURL+"/api/health", 200)
	if err := StartApplication(id, ApplicationCallbacks{}); err == nil {
		t.Fatal("partial restart must not leak backend/gateway")
	}
	if err := os.WriteFile(marker, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := StartService(id, "frontend", ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	applicationGET(t, state.GatewayURL+"/", 200)
}

func TestApplicationStopDuringHealthCheckDoesNotResurrect(t *testing.T) {
	id, _ := applicationFixture(t, false, map[string]string{"POORCLOUD_HEALTH_MARKER": filepath.Join(t.TempDir(), "never")})
	started := make(chan struct{}, 1)
	result := make(chan error, 1)
	go func() {
		result <- StartApplication(id, ApplicationCallbacks{OnLifecycle: func(_, _, event string, _ map[string]interface{}) {
			if event == "command-started" {
				started <- struct{}{}
			}
		}})
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("child did not start")
	}
	if err := StopApplication(id); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("canceled startup succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("startup did not finish on stop")
	}
	state := applicationState(t, id)
	if state.ProcessStatus != "stopped" || state.HealthStatus != "unknown" {
		t.Fatalf("stop resurrected: %+v", state)
	}
}

func TestApplicationFrontendOnlyAndEarlyExit(t *testing.T) {
	t.Run("standalone frontend", func(t *testing.T) {
		id, cfg := applicationFixture(t, false, nil)
		if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
			t.Fatal(err)
		}
		if body := applicationGET(t, serviceURL(cfg.Services[0])+"/", 200); body != "frontend||/" {
			t.Fatal(body)
		}
	})
	t.Run("exit before health", func(t *testing.T) {
		id, _ := applicationFixture(t, false, map[string]string{"POORCLOUD_EXIT_EARLY": "1"})
		start := time.Now()
		if err := StartApplication(id, ApplicationCallbacks{}); err == nil {
			t.Fatal("early exit succeeded")
		}
		if time.Since(start) > 3*time.Second {
			t.Fatal("early exit waited for entire health timeout")
		}
		state := applicationState(t, id)
		if state.ProcessStatus != "failed" {
			t.Fatalf("early exit state: %+v", state)
		}
	})
}

func TestStopApplicationBorrowedAdmissionUnblocksOwner(t *testing.T) {
	core.SetStorageDir(t.TempDir())
	t.Cleanup(core.ResetStorageDir)
	id, _ := applicationFixture(t, false, nil)
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	token, err := AcquireProjectAdmission(id, "held stop test")
	if err != nil {
		t.Fatal(err)
	}
	tokenHeld := true
	defer func() {
		if tokenHeld {
			token.Release()
		}
	}()

	type stopResult struct {
		name string
		err  error
	}
	results := make(chan stopResult, 2)
	go func() { results <- stopResult{"normal", StopApplication(id)} }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		registry.mu.RLock()
		p := registry.projects[id]
		registered := p != nil && p.stopDone != nil
		var runID string
		if p != nil {
			runID = p.RunID
		}
		registry.mu.RUnlock()
		if registered {
			go func() { results <- stopResult{"borrowed", stopApplicationRunAdmitted(id, runID, token)} }()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("normal stop did not register")
		}
		time.Sleep(time.Millisecond)
	}

	for range 2 {
		select {
		case result := <-results:
			if result.err != nil {
				t.Fatalf("%s stop: %v", result.name, result.err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("stop waiter did not drain")
		}
	}
	if _, err := AcquireProjectAdmission(id, "competing stop"); err == nil {
		t.Fatal("borrowed admission released before owner")
	}
	token.Release()
	tokenHeld = false
	admitted, err := AcquireProjectAdmission(id, "after stop")
	if err != nil {
		t.Fatalf("admission unavailable after owner release: %v", err)
	}
	admitted.Release()
}

func TestRemoveRunningApplicationCompletesAndRejectsUnknownProject(t *testing.T) {
	core.SetStorageDir(t.TempDir())
	t.Cleanup(core.ResetStorageDir)
	id, cfg := applicationFixture(t, true, nil)
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	state := applicationState(t, id)
	if state.ProcessStatus != "running" {
		t.Fatalf("application not running: %+v", state)
	}

	removed := make(chan error, 1)
	go func() { removed <- RemoveProject(id) }()
	select {
	case err := <-removed:
		if err != nil {
			t.Fatalf("remove running application: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("remove running application timed out")
	}

	for _, project := range ListProjects() {
		if project.ProjectID == id {
			t.Fatalf("removed project remains registered: %+v", project)
		}
	}
	for _, service := range cfg.Services {
		conn, err := net.DialTimeout("tcp", serviceURL(service), 100*time.Millisecond)
		if err == nil {
			conn.Close()
			t.Fatalf("service %s still accepts connections", service.ServiceID)
		}
	}
	if err := RemoveProject(id); err == nil || err.Error() != fmt.Sprintf("project %s not found", id) {
		t.Fatalf("remove completed project: got %v, want project %s not found", err, id)
	}
}

func TestApplicationBlockedRemovalJournalKeepsRunningProcess(t *testing.T) {
	core.SetStorageDir(t.TempDir())
	t.Cleanup(core.ResetStorageDir)
	id, cfg := applicationFixture(t, false, nil)
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	before := applicationState(t, id)
	if before.ProcessStatus != "running" || len(before.Services) != 1 || before.Services[0].Health != "healthy" {
		t.Fatalf("application not healthy before journal failure: %+v", before)
	}

	journalPath, err := pendingRemovalPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(journalPath, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(journalPath) })
	if err := RemoveProject(id); err == nil {
		t.Fatal("project removal succeeded with blocked journal path")
	}
	after := applicationState(t, id)
	if after.RunID != before.RunID || after.ProcessStatus != "running" || len(after.Services) != 1 || after.Services[0].RunID != before.Services[0].RunID || after.Services[0].Health != "healthy" {
		t.Fatalf("blocked removal journal changed project state: before=%+v after=%+v", before, after)
	}
	applicationGET(t, serviceURL(cfg.Services[0]), 200)
}

func TestApplicationRecoversBackendFailureBeforeGatewayCreation(t *testing.T) {
	id, _ := applicationFixture(t, true, nil)
	marker := filepath.Join(t.TempDir(), "backend-ready")
	p, _ := SnapshotProject(id)
	cfg := cloneProjectConfig(p.Config)
	cfg.Services[0].EnvBindings["POORCLOUD_HEALTH_MARKER"] = marker
	if err := UpdateProjectSettings(id, cfg, p.ConfigRevision); err != nil {
		t.Fatal(err)
	}
	if err := StartApplication(id, ApplicationCallbacks{}); err == nil {
		t.Fatal("unhealthy backend accepted")
	}
	if err := os.WriteFile(marker, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := StartService(id, "backend", ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	if err := StartService(id, "frontend", ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	state := applicationState(t, id)
	if state.GatewayURL == "" || state.ProcessStatus != "running" {
		t.Fatalf("recovery missing routing: %+v", state)
	}
	applicationGET(t, state.GatewayURL+"/api/check", 200)
	applicationGET(t, state.GatewayURL+"/", 200)
}
