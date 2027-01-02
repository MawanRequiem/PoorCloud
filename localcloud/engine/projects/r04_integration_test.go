package projects

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"localcloud/engine/core"
	"localcloud/engine/operations"
	"localcloud/engine/process"
	"localcloud/engine/scanner"
)

func TestR04BuildHelper(t *testing.T) {
	if os.Getenv("POORCLOUD_R04_BUILD") != "1" {
		return
	}
	content, err := os.ReadFile("content.txt")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(4)
	}
	value := string(bytes.TrimSpace(content))
	if value == "FAIL" {
		os.Exit(7)
	}
	if value == "SLEEP" {
		time.Sleep(5 * time.Second)
	}
	if err := os.MkdirAll("dist", 0755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(5)
	}
	output := []byte(value)
	if value == "LARGE" {
		output = bytes.Repeat([]byte("A"), 8*1024*1024)
	}
	if err := os.WriteFile(filepath.Join("dist", "index.html"), output, 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(6)
	}
}

func TestR04SSRHelper(t *testing.T) {
	if os.Getenv("POORCLOUD_R04_SSR") != "1" {
		return
	}
	target := os.Getenv("SSR_API_URL")
	response, err := http.Get(target)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(4)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 4096))
	response.Body.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(5)
	}
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ssr:" + string(body)))
	})
	if err := http.ListenAndServe(net.JoinHostPort(os.Getenv("HOST"), os.Getenv("PORT")), nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(6)
	}
}

func r04Reset(t *testing.T) string {
	t.Helper()
	storage := t.TempDir()
	core.SetStorageDir(storage)
	t.Cleanup(core.ResetStorageDir)
	ResetForTesting(storage)
	return storage
}

func r04StaticConfig(t *testing.T, root string, pair bool) ProjectConfig {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := ProjectConfig{Health: DefaultHealthConfig(), Publishing: DefaultPublishingConfig()}
	if pair {
		cfg.Services = append(cfg.Services, ServiceConfig{
			ServiceID: "backend", Role: ServiceRoleBackend, RootDir: root, RuntimeKind: RuntimeKindNative,
			Runtime: ServiceRuntimeCustom, DevCommand: &StructuredCommand{Executable: executable, Args: []string{"-test.run=^TestApplicationHTTPHelper$"}},
			Port: applicationFreePort(t), BindAddress: "127.0.0.1", Health: HealthConfig{Path: "/health", ExpectedStatus: 200, StartupSeconds: 5},
			MemoryMB: 512, CPUCores: 1, EnvBindings: map[string]string{"POORCLOUD_HTTP_HELPER": "1", "POORCLOUD_ROLE": "backend"},
		})
	}
	role := ServiceRoleWeb
	if pair {
		role = ServiceRoleFrontend
	}
	cfg.Services = append(cfg.Services, ServiceConfig{
		ServiceID: "static", Role: role, RootDir: root, RuntimeKind: RuntimeKindNative, Runtime: ServiceRuntimeCustom,
		BuildCommand: &StructuredCommand{Executable: executable, Args: []string{"-test.run=^TestR04BuildHelper$"}},
		PreviewKind:  PreviewKindStatic, OutputDir: "dist", Port: applicationFreePort(t), BindAddress: "127.0.0.1",
		Health: DefaultHealthConfig(), MemoryMB: 512, CPUCores: 1,
		EnvBindings: map[string]string{"POORCLOUD_R04_BUILD": "1"},
	})
	if pair {
		cfg.BackendEndpoint = &BackendEndpointConfig{Mode: EndpointModeLocal, GatewayMode: GatewayModeGateway, APIPrefix: "/api"}
	}
	cfg.Run.ProjectPath, cfg.Run.Port = root, cfg.Services[0].Port
	return cfg
}

func r04Register(t *testing.T, cfg ProjectConfig) string {
	t.Helper()
	root := cfg.Run.ProjectPath
	id, err := RegisterApplicationWithConfig(&scanner.ApplicationScanResult{Name: "r04", RootDir: root}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = RemoveProject(id) })
	return id
}

func r04WaitOperation(t *testing.T, operationID string) operations.OperationState {
	t.Helper()
	// A cold Go build may need to compile the standard library.
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	// Failed and canceled builds are expected in some cases. Assert their
	// terminal state in the caller, not the waiter's success result.
	waitErr := WaitForProjectOperation(ctx, operationID)
	state, err := GetProjectOperation(operationID)
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil || state.Status == string(operations.StatusRunning) {
		t.Fatalf("build operation %s did not finish: %v", operationID, waitErr)
	}
	return state
}

func r04Build(t *testing.T, projectID, serviceID string, revision int64) operations.OperationState {
	t.Helper()
	state, err := BuildService(projectID, serviceID, revision)
	if err != nil {
		t.Fatal(err)
	}
	return r04WaitOperation(t, state.ID)
}

func r04Get(t *testing.T, target string, wantStatus int) string {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	response, err := client.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 16*1024*1024))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != wantStatus {
		t.Fatalf("GET %s: status %d, want %d: %s", target, response.StatusCode, wantStatus, body)
	}
	return string(body)
}

func r04State(t *testing.T, projectID string) ProjectState {
	t.Helper()
	for _, state := range ListProjects() {
		if state.ProjectID == projectID {
			return state
		}
	}
	t.Fatal("project missing")
	return ProjectState{}
}

func r04ServiceState(t *testing.T, projectID, serviceID string) ServiceState {
	t.Helper()
	state := r04State(t, projectID)
	for _, service := range state.Services {
		if service.ServiceID == serviceID {
			return service
		}
	}
	t.Fatal("service missing")
	return ServiceState{}
}

func r04WriteContent(t *testing.T, root, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "content.txt"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestR04StaticStandaloneAndSameURLRebuild(t *testing.T) {
	r04Reset(t)
	root := t.TempDir()
	r04WriteContent(t, root, "A")
	id := r04Register(t, r04StaticConfig(t, root, false))
	operation := r04Build(t, id, "static", 1)
	if operation.Status != string(operations.StatusSucceeded) || operation.ArtifactID == "" {
		t.Fatalf("unexpected build operation: %+v", operation)
	}
	preview, err := StartPreview(t.Context(), id, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := r04Get(t, preview.URL, 200); got != "A" {
		t.Fatalf("initial preview body = %q", got)
	}
	state := r04ServiceState(t, id, "static")
	if state.Status != "running" || state.RuntimeMode != "static" || state.PID != 0 {
		t.Fatalf("static state = %+v", state)
	}

	r04WriteContent(t, root, "B")
	second := r04Build(t, id, "static", 1)
	if second.Status != string(operations.StatusSucceeded) {
		t.Fatalf("rebuild operation = %+v", second)
	}
	secondPreview, err := StartPreview(t.Context(), id, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	if secondPreview.URL != preview.URL {
		t.Fatalf("gateway URL changed: %q then %q", preview.URL, secondPreview.URL)
	}
	if got := r04Get(t, secondPreview.URL, 200); got != "B" {
		t.Fatalf("rebuilt preview body = %q", got)
	}
}

func TestR04CancelPreviewWhileBackendChecksReadiness(t *testing.T) {
	r04Reset(t)
	root := t.TempDir()
	r04WriteContent(t, root, "A")
	cfg := r04StaticConfig(t, root, true)
	cfg.Services[0].EnvBindings["POORCLOUD_HEALTH_MARKER"] = filepath.Join(root, "not-ready")
	cfg.Services[0].Health.StartupSeconds = 10
	id := r04Register(t, cfg)
	r04Build(t, id, "static", 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := StartPreview(ctx, id, "static", 1)
		result <- err
	}()
	deadline := time.After(5 * time.Second)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for r04ServiceState(t, id, "backend").Status != "running" {
		select {
		case err := <-result:
			t.Fatalf("preview returned before cancellation: %v", err)
		case <-deadline:
			t.Fatal("backend did not start")
		case <-ticker.C:
		}
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("preview cancellation: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("preview waited for the readiness deadline after cancellation")
	}
	if p := r04State(t, id); p.ProcessStatus != "stopped" || p.GatewayURL != "" {
		t.Fatalf("canceled preview left an active run: %+v", p)
	}
}

func TestR04ReviewedLaunchBuildsStaticBeforeStartingBackend(t *testing.T) {
	r04Reset(t)
	root := t.TempDir()
	r04WriteContent(t, root, "FAIL")
	id := r04Register(t, r04StaticConfig(t, root, true))
	cb := ApplicationCallbacks{BuildMissing: true}
	if err := StartApplication(id, cb); err == nil || !strings.Contains(err.Error(), "build") {
		t.Fatalf("launch accepted a failed build: %v", err)
	}
	if service := r04ServiceState(t, id, "backend"); service.Status == "running" {
		t.Fatal("failed build started the backend")
	}
	r04WriteContent(t, root, "A")
	if err := StartApplication(id, cb); err != nil {
		t.Fatal(err)
	}
	p := r04State(t, id)
	if got := r04Get(t, p.GatewayURL, 200); got != "A" || p.TunnelURL != "" {
		t.Fatalf("private launch did not serve the new build: %q, public URL %q", got, p.TunnelURL)
	}
}

func TestR04StaleApplicationStopDoesNotCancelNewBuild(t *testing.T) {
	r04Reset(t)
	root := t.TempDir()
	r04WriteContent(t, root, "SLEEP")
	id := r04Register(t, r04StaticConfig(t, root, false))
	build, err := BuildService(id, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := stopApplicationRun(id, "superseded-run"); err != nil {
		t.Fatal(err)
	}
	if err := WaitForProjectOperation(t.Context(), build.ID); err != nil {
		t.Fatalf("stale application stop canceled new build: %v", err)
	}
}

func TestR04StaticPairRoutingAndFailureRetainsPreview(t *testing.T) {
	r04Reset(t)
	root := t.TempDir()
	r04WriteContent(t, root, "A")
	id := r04Register(t, r04StaticConfig(t, root, true))
	r04Build(t, id, "static", 1)
	preview, err := StartPreview(t.Context(), id, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := r04Get(t, preview.URL, 200); got != "A" {
		t.Fatalf("static body = %q", got)
	}
	if got := r04Get(t, preview.URL+"/api/check", 200); !strings.Contains(got, "backend|") {
		t.Fatalf("API body = %q", got)
	}

	r04WriteContent(t, root, "FAIL")
	failed := r04Build(t, id, "static", 1)
	if failed.Status != string(operations.StatusFailed) {
		t.Fatalf("failed build operation = %+v", failed)
	}
	if got := r04Get(t, preview.URL, 200); got != "A" {
		t.Fatalf("failed rebuild replaced preview: %q", got)
	}
}

func TestR04HTTPLeaseHeldDuringRebuild(t *testing.T) {
	r04Reset(t)
	root := t.TempDir()
	r04WriteContent(t, root, "LARGE")
	id := r04Register(t, r04StaticConfig(t, root, false))
	r04Build(t, id, "static", 1)
	preview, err := StartPreview(t.Context(), id, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodGet, preview.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := (&http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 15 * time.Second}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	first := make([]byte, 1)
	if _, err := io.ReadFull(response.Body, first); err != nil || first[0] != 'A' {
		t.Fatalf("leased response first byte = %q, err=%v", first, err)
	}
	time.Sleep(100 * time.Millisecond)
	r04WriteContent(t, root, "FAIL")
	failed := r04Build(t, id, "static", 1)
	if failed.Status != string(operations.StatusFailed) {
		t.Fatalf("failed rebuild = %+v", failed)
	}
	if got := r04Get(t, preview.URL, 200); len(got) != 8*1024*1024 || !bytes.Equal([]byte(got), bytes.Repeat([]byte("A"), 8*1024*1024)) {
		t.Fatalf("failed rebuild replaced preview: length=%d", len(got))
	}
	r04WriteContent(t, root, "C")
	rebuild := r04Build(t, id, "static", 1)
	if rebuild.Status != string(operations.StatusSucceeded) {
		t.Fatalf("rebuild = %+v", rebuild)
	}
	secondPreview, err := StartPreview(t.Context(), id, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	if secondPreview.URL != preview.URL {
		t.Fatalf("gateway URL changed: %q then %q", preview.URL, secondPreview.URL)
	}
	if got := r04Get(t, secondPreview.URL, 200); got != "C" {
		t.Fatalf("restarted preview body = %q", got)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 8*1024*1024-1))
	if err != nil {
		t.Fatalf("leased response could not complete: %v", err)
	}
	if len(body) != 8*1024*1024-1 || !bytes.Equal(body, bytes.Repeat([]byte("A"), len(body))) {
		t.Fatalf("leased response changed: length=%d first=%q", len(body), body[:1])
	}
}

func TestR04ConcurrentBuildAttemptsAndStopDuringBuild(t *testing.T) {
	storage := r04Reset(t)
	root := t.TempDir()
	r04WriteContent(t, root, "SLEEP")
	id := r04Register(t, r04StaticConfig(t, root, false))
	first, err := BuildService(id, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := BuildService(id, "static", 1); err == nil || !strings.Contains(err.Error(), "already has a build") {
		t.Fatalf("second build error = %v", err)
	}
	if err := StopProject(id); err != nil {
		t.Fatal(err)
	}
	stopped := r04WaitOperation(t, first.ID)
	if stopped.Status != string(operations.StatusCanceled) {
		t.Fatalf("stopped build operation = %+v", stopped)
	}
	state := r04State(t, id)
	if state.ProcessStatus != "stopped" || state.GatewayURL != "" {
		t.Fatalf("project state after stop during build = %+v", state)
	}
	r04RequireNoStagedArtifacts(t, storage)
}

func r04RequireNoStagedArtifacts(t *testing.T, storage string) {
	t.Helper()
	artifactRoot := filepath.Join(storage, "artifacts")
	entries, err := os.ReadDir(artifactRoot)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".artifact-") {
			t.Fatalf("stopped build left staged artifact %s", entry.Name())
		}
	}
}

func TestR04StaleBuildSuccessIsDiscarded(t *testing.T) {
	storage := r04Reset(t)
	root := t.TempDir()
	r04WriteContent(t, root, "SLEEP")
	id := r04Register(t, r04StaticConfig(t, root, false))
	operation, err := BuildService(id, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Config.Services[0].EnvBindings["POORCLOUD_R04_CHANGED"] = "1"
	if err := UpdateProjectSettings(id, snapshot.Config, snapshot.ConfigRevision); err != nil {
		t.Fatal(err)
	}
	finished := r04WaitOperation(t, operation.ID)
	if finished.Status != string(operations.StatusCanceled) || finished.ErrorCode != "superseded" {
		t.Fatalf("stale build operation = %+v", finished)
	}
	if service := r04ServiceState(t, id, "static"); service.Artifact != nil {
		t.Fatalf("stale build was recorded: %+v", service.Artifact)
	}
	r04RequireNoStagedArtifacts(t, storage)
}

func TestR04ChangedEndpointRejectsOldArtifact(t *testing.T) {
	r04Reset(t)
	root := t.TempDir()
	r04WriteContent(t, root, "A")
	id := r04Register(t, r04StaticConfig(t, root, true))
	r04Build(t, id, "static", 1)
	preview, err := StartPreview(t.Context(), id, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := r04Get(t, preview.URL, 200); got != "A" {
		t.Fatalf("preview body = %q", got)
	}
	if err := StopApplication(id); err != nil {
		t.Fatal(err)
	}
	snapshot, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	// Change the mounted endpoint contract while retaining the managed pair.
	// Switching a pair to an external backend is intentionally invalid; a
	// prefix change exercises the same stale-artifact guard without violating
	// the supported topology.
	snapshot.Config.BackendEndpoint.APIPrefix = "/v1"
	if err := UpdateProjectSettings(id, snapshot.Config, snapshot.ConfigRevision); err != nil {
		t.Fatal(err)
	}
	revision := r04State(t, id).ConfigRevision
	if _, err := StartPreview(t.Context(), id, "static", revision); err == nil || !strings.Contains(err.Error(), "current successful build") {
		t.Fatalf("changed endpoint accepted old artifact: %v", err)
	}
}

func TestR04SSRPreviewRequiresBuildAndPerformsBackendFetch(t *testing.T) {
	r04Reset(t)
	root := t.TempDir()
	r04WriteContent(t, root, "FAIL")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := ProjectConfig{
		Run: processRunConfig(root), Health: DefaultHealthConfig(), Publishing: DefaultPublishingConfig(),
		BackendEndpoint: &BackendEndpointConfig{
			Mode: EndpointModeLocal, GatewayMode: GatewayModeGateway, APIPrefix: "/api",
			Bindings: []EndpointBinding{
				{Consumer: EndpointConsumerBrowser, EnvKey: "VITE_API_URL"},
				{Consumer: EndpointConsumerServer, EnvKey: "SSR_API_URL"},
			},
		},
	}
	cfg.Services = []ServiceConfig{
		{
			ServiceID: "backend", Role: ServiceRoleBackend, RootDir: root, RuntimeKind: RuntimeKindNative,
			Runtime: ServiceRuntimeCustom, DevCommand: &StructuredCommand{Executable: executable, Args: []string{"-test.run=^TestApplicationHTTPHelper$"}},
			Port: applicationFreePort(t), BindAddress: "127.0.0.1", Health: HealthConfig{Path: "/health", ExpectedStatus: 200, StartupSeconds: 5},
			MemoryMB: 512, CPUCores: 1, EnvBindings: map[string]string{"POORCLOUD_HTTP_HELPER": "1", "POORCLOUD_ROLE": "backend"},
		},
		{
			ServiceID: "ssr", Role: ServiceRoleFrontend, RootDir: root, RuntimeKind: RuntimeKindNative, Runtime: ServiceRuntimeCustom,
			BuildCommand:   &StructuredCommand{Executable: executable, Args: []string{"-test.run=^TestR04BuildHelper$"}},
			PreviewCommand: &StructuredCommand{Executable: executable, Args: []string{"-test.run=^TestR04SSRHelper$"}},
			PreviewKind:    PreviewKindCommand, Port: applicationFreePort(t), BindAddress: "127.0.0.1",
			Health: HealthConfig{Path: "/", ExpectedStatus: 200, StartupSeconds: 5}, MemoryMB: 512, CPUCores: 1,
			EnvBindings: map[string]string{"POORCLOUD_R04_BUILD": "1", "POORCLOUD_R04_SSR": "1"},
		},
	}
	id := r04Register(t, cfg)
	failed := r04Build(t, id, "ssr", 1)
	if failed.Status != string(operations.StatusFailed) {
		t.Fatalf("initial SSR build = %+v", failed)
	}
	if _, err := StartPreview(t.Context(), id, "ssr", 1); err == nil || !strings.Contains(err.Error(), "current successful build") {
		t.Fatalf("preview accepted failed build: %v", err)
	}
	if err := StartApplication(id, ApplicationCallbacks{}); err == nil || !strings.Contains(err.Error(), "current successful build") {
		t.Fatalf("regular start did not enforce the production build: %v", err)
	}
	if state := r04State(t, id); state.RunID != "" {
		t.Fatalf("missing build started the backend: %+v", state)
	}
	r04WriteContent(t, root, "BUILD")
	built := r04Build(t, id, "ssr", 1)
	if built.Status != string(operations.StatusSucceeded) {
		t.Fatalf("SSR build = %+v", built)
	}
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	if service := r04ServiceState(t, id, "ssr"); service.RuntimeMode != "command" {
		t.Fatalf("regular start did not use production mode: %+v", service)
	}
	body := r04Get(t, r04State(t, id).GatewayURL, 200)
	if !strings.HasPrefix(body, "ssr:backend|") {
		t.Fatalf("SSR response did not perform backend fetch: %q", body)
	}
	if _, err := BuildService(id, "ssr", 1); err == nil || !strings.Contains(err.Error(), "stop service ssr") {
		t.Fatalf("active SSR rebuild error = %v", err)
	}
	if err := StopApplication(id); err != nil {
		t.Fatal(err)
	}
	r04WriteContent(t, root, "FAIL")
	failedRebuild := r04Build(t, id, "ssr", 1)
	if failedRebuild.Status != string(operations.StatusFailed) {
		t.Fatalf("failed stopped SSR rebuild = %+v", failedRebuild)
	}
	if state := r04State(t, id); state.ProcessStatus != "stopped" {
		t.Fatalf("failed SSR rebuild started application: %+v", state)
	}
	if logs := process.GetServiceLogs(id, "ssr"); len(logs) == 0 {
		t.Fatal("failed SSR rebuild retained no logs")
	}
}

func processRunConfig(root string) process.RunConfig {
	return process.RunConfig{ProjectPath: root, Port: 0, MemoryMB: 512, CPUCores: 1}
}

func TestR04GlobalBuildBoundAndRemoveDuringLease(t *testing.T) {
	r04Reset(t)
	projects := make([]string, 0, 3)
	for index := 0; index < 3; index++ {
		root := t.TempDir()
		r04WriteContent(t, root, "SLEEP")
		id := r04Register(t, r04StaticConfig(t, root, false))
		projects = append(projects, id)
	}
	for _, id := range projects[:2] {
		if _, err := BuildService(id, "static", 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := BuildService(projects[2], "static", 1); err == nil || !strings.Contains(err.Error(), "build limit") {
		t.Fatalf("global build bound error = %v", err)
	}
	for _, id := range projects[:2] {
		if err := StopProject(id); err != nil {
			t.Fatal(err)
		}
	}

	root := t.TempDir()
	r04WriteContent(t, root, "LARGE")
	id := r04Register(t, r04StaticConfig(t, root, false))
	r04Build(t, id, "static", 1)
	preview, err := StartPreview(t.Context(), id, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	key := buildKey{projectID: id, serviceID: "static"}
	staticArtifactRuntimes.mu.Lock()
	runtime := staticArtifactRuntimes.runtimes[key]
	staticArtifactRuntimes.mu.Unlock()
	lease, err := runtime.store.Acquire(preview.Artifact.ArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if err := RemoveProject(id); err != nil {
		t.Fatal(err)
	}
	file, info, err := lease.Open("index.html")
	if err != nil {
		t.Fatalf("remove invalidated artifact lease: %v", err)
	}
	body, err := io.ReadAll(io.LimitReader(file, info.Size()))
	closeErr := file.Close()
	if err != nil {
		t.Fatalf("leased artifact read: %v", err)
	}
	if len(body) != 8*1024*1024 {
		t.Fatalf("leased artifact length = %d", len(body))
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	lease.Release()
	if _, err := os.Stat(lease.Metadata().Root); !os.IsNotExist(err) {
		t.Fatalf("removed project retained static build after last release: %v", err)
	}
}

func TestR04RestartRestoresStoppedAndReusesVerifiedBuild(t *testing.T) {
	storage := r04Reset(t)
	root := t.TempDir()
	r04WriteContent(t, root, "A")
	id := r04Register(t, r04StaticConfig(t, root, false))
	r04Build(t, id, "static", 1)
	preview, err := StartPreview(t.Context(), id, "static", 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := r04Get(t, preview.URL, 200); got != "A" {
		t.Fatalf("preview body = %q", got)
	}
	if err := StopApplication(id); err != nil {
		t.Fatal(err)
	}
	ResetForTesting(storage)
	if err := LoadPersisted(); err != nil {
		t.Fatal(err)
	}
	state := r04State(t, id)
	if state.ProcessStatus != "stopped" || state.GatewayURL != "" {
		t.Fatalf("restarted project was not stopped: %+v", state)
	}
	service := r04ServiceState(t, id, "static")
	if service.Status != "stopped" || service.Artifact != nil {
		t.Fatalf("unvalidated artifact metadata was exposed after restart: %+v", service)
	}
	r04WriteContent(t, root, "FAIL")
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	if got := r04Get(t, r04State(t, id).GatewayURL, 200); got != "A" {
		t.Fatalf("restored preview = %q", got)
	}
	if err := StopApplication(id); err != nil {
		t.Fatal(err)
	}
	ResetForTesting(storage)
	if err := LoadPersisted(); err != nil {
		t.Fatal(err)
	}
	directory, err := buildArtifactDirectory(id, "static")
	if err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(directory, ".artifact-*", "index.html"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("cached files: %v, %v", matches, err)
	}
	if err := os.WriteFile(matches[0], []byte("X"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := StartPreview(t.Context(), id, "static", state.ConfigRevision); err == nil || !strings.Contains(err.Error(), "verification failed") {
		t.Fatalf("tampered cached bytes were not refused: %v", err)
	}
}
