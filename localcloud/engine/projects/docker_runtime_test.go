package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"localcloud/engine/process"
)

func TestDockerRunRejectsBindInspectionMismatch(t *testing.T) {
	cfg := ServiceConfig{Port: 3180, MemoryMB: 128, CPUCores: 0.5, Docker: &DockerServiceConfig{DeclaredContainerPort: 8080}}
	image := "sha256:" + strings.Repeat("a", 64)
	prepared := dockerPrepared{Image: image, Entrypoint: []string{"serve"}, BindMounts: []DockerBindMount{{Source: "/authorized/source", Target: "/data", ReadOnly: true}}}
	valid := fmt.Sprintf(`{"Image":%q,"Path":"serve","Mounts":[{"Type":"bind","Source":"/authorized/source","Destination":"/data","RW":false,"Propagation":"rprivate"}],"HostConfig":{"Mounts":[{"Type":"bind","Source":"/authorized/source","Target":"/data","ReadOnly":true,"BindOptions":{"NonRecursive":true}}],"Memory":134217728,"NanoCpus":500000000,"PidsLimit":256,"NetworkMode":"bridge","RestartPolicy":{"Name":"no"},"PortBindings":{"8080/tcp":[{"HostIP":"127.0.0.1","HostPort":"3180"}]}}}`, image)
	for _, tc := range []struct{ name, old, replacement string }{
		{name: "exact"},
		{"different source", `"/authorized/source"`, `"/another/source"`},
		{"different target", `"Destination":"/data"`, `"Destination":"/other"`},
		{"different mode", `"RW":false`, `"RW":true`},
		{"recursive", `"NonRecursive":true`, `"NonRecursive":false`},
		{"propagation", `"rprivate"`, `"rshared"`},
		{"auto-create", `"NonRecursive":true`, `"NonRecursive":true,"CreateMountpoint":true`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			document := valid
			if tc.old != "" {
				document = strings.Replace(valid, tc.old, tc.replacement, 1)
			}
			var state dockerRunInspection
			if err := json.Unmarshal([]byte(document), &state); err != nil {
				t.Fatal(err)
			}
			if err := verifyDockerRun(state, prepared, cfg); (err == nil) != (tc.old == "") {
				t.Fatalf("unexpected inspection result: %v", err)
			}
		})
	}
}

func TestDockerRunRejectsUnexpectedOwnershipSettings(t *testing.T) {
	cfg := ServiceConfig{Port: 3180, MemoryMB: 128, CPUCores: 0.5, Docker: &DockerServiceConfig{DeclaredContainerPort: 8080}}
	image := "sha256:" + strings.Repeat("a", 64)
	prepared := dockerPrepared{Image: image, Entrypoint: []string{"/bin/server"}, Command: []string{"arg with space"}}
	document := fmt.Sprintf(`{"Image":%q,"Path":"/bin/server","Args":["arg with space"],"HostConfig":{"Memory":134217728,"NanoCpus":500000000,"PidsLimit":256,"NetworkMode":"bridge","RestartPolicy":{"Name":"no"},"PortBindings":{"8080/tcp":[{"HostIP":"127.0.0.1","HostPort":"3180"}]}}}`, image)
	var state dockerRunInspection
	if err := json.Unmarshal([]byte(document), &state); err != nil {
		t.Fatal(err)
	}
	if err := verifyDockerRun(state, prepared, cfg); err != nil {
		t.Fatal(err)
	}
	state.HostConfig.PortBindings["8080/tcp"][0].HostIP = "0.0.0.0"
	if err := verifyDockerRun(state, prepared, cfg); err == nil {
		t.Fatal("accepted public Docker port")
	}
}

// Requires a locally available Node image without declared volumes.
// Uses only a disposable container, no volumes, pulls or host mounts.
func TestDockerOwnedServiceLifecycleNative(t *testing.T) {
	image := os.Getenv("POORCLOUD_TEST_DOCKER")
	if image == "" {
		t.Skip("set POORCLOUD_TEST_DOCKER to a local Node image without declared volumes")
	}
	storage := r04Reset(t)
	unrelated, checkUnrelatedRunning := newDockerLinkFixture(t, image, "")
	if err := DockerContainerAction(t.Context(), unrelated, "start"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	path := filepath.Join(root, "compose.yaml")
	port := applicationFreePort(t)
	source := fmt.Sprintf("services:\n  web:\n    image: %q\n    entrypoint: ['node']\n    command: ['-e', %q]\n    ports: ['127.0.0.1:%d:8080/tcp']\n", image, `console.log('fixture stdout');console.error('fixture stderr');require('http').createServer((req,res)=>res.end('owned fixture')).listen(8080,'0.0.0.0')`, port)
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := r03Service(root, ServiceRuntimeCustom, ServiceRoleWeb, port)
	cfg.RuntimeKind = RuntimeKindDocker
	cfg.Docker = &DockerServiceConfig{AuthorizedComposePaths: []string{path}, SelectedService: "web", DeclaredContainerPort: 8080}
	cfg.Health = HealthConfig{Path: "/hostname", ExpectedStatus: 200, StartupSeconds: 5}
	cfg.MemoryMB = 128
	cfg.CPUCores = 0.5
	id := r04Register(t, ProjectConfig{Run: processRunConfig(root), Services: []ServiceConfig{cfg}})
	measured := make(chan int64, 1)
	if err := StartApplication(id, ApplicationCallbacks{OnResource: func(project, service, appRunID, serviceRunID string, ram int64, cpu float64, timestamp int64) {
		if project == id && service == cfg.ServiceID && appRunID != "" && serviceRunID != "" && ram >= 0 && cpu >= 0 && timestamp > 0 {
			select {
			case measured <- ram:
			default:
			}
		}
	}}); err != nil {
		t.Fatal(err)
	}
	state := r04ServiceState(t, id, cfg.ServiceID)
	if state.RuntimeMode != "docker" || state.PID != 0 || state.Health != "healthy" {
		t.Fatalf("unexpected service state: %+v", state)
	}
	if body := r04Get(t, serviceURL(cfg)+"/hostname", http.StatusOK); body != "owned fixture" {
		t.Fatalf("unexpected response: %q", body)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		var stdout, stderr bool
		for _, entry := range process.GetServiceLogs(id, cfg.ServiceID) {
			if entry.RunID == state.RunID {
				stdout = stdout || entry.Text == "fixture stdout"
				stderr = stderr || entry.Text == "fixture stderr"
			}
		}
		if stdout && stderr {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Docker stdout or stderr missing from current service logs")
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case ram := <-measured:
		if ram <= 0 || ram > cfg.MemoryMB {
			t.Fatalf("unexpected Docker memory sample: %d MiB", ram)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("no current container resource sample")
	}
	if err := StopApplication(id); err != nil {
		t.Fatal(err)
	}
	checkUnrelatedRunning("true")
	if state = r04ServiceState(t, id, cfg.ServiceID); state.Status != "stopped" {
		t.Fatalf("Docker stop state: %+v", state)
	}

	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	registry.mu.RLock()
	run := registry.projects[id].serviceRuns[cfg.ServiceID]
	registry.mu.RUnlock()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := run.docker.stop(ctx); err != nil {
			t.Error(err)
		}
	})
	object := DockerObject{Kind: "container", ID: run.docker.ID, Daemon: run.docker.Daemon}
	if err := DockerContainerAction(t.Context(), object, "cleanup"); err == nil || !strings.Contains(err.Error(), "active project run") {
		t.Fatalf("expected active-owner rejection, got %v", err)
	}
	run.cancel()
	ResetForTesting(storage)
	if err := DockerContainerAction(t.Context(), object, "cleanup"); err != nil {
		t.Fatalf("reconcile abandoned container: %v", err)
	}
	checkUnrelatedRunning("true")
	if _, err := os.Stat(run.docker.path); !os.IsNotExist(err) {
		t.Fatalf("reconciled container left a receipt: %v", err)
	}
	data, err := dockerCommand(t.Context(), "--host", run.docker.Endpoint, "container", "ls", "--all", "--quiet", "--filter", "id="+object.ID)
	if err != nil || len(data) != 0 {
		t.Fatalf("reconciled container still present or not verified: %q, %v", data, err)
	}
}

func TestDockerOwnedBindMountsNative(t *testing.T) {
	image := os.Getenv("POORCLOUD_TEST_DOCKER")
	if image == "" {
		t.Skip("requires local Node image")
	}
	r04Reset(t)
	root := t.TempDir()
	fixture := filepath.Join(root, "read.txt")
	if err := os.WriteFile(fixture, []byte("disposable"), 0600); err != nil {
		t.Fatal(err)
	}
	// The container drops DAC override and may run under a different UID.
	// Keep the parent private; test read-only enforcement at the mount itself.
	output := filepath.Join(root, "writable space")
	if err := os.Mkdir(output, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(fixture, 0666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(output, 0777); err != nil {
		t.Fatal(err)
	}
	path, port := filepath.Join(root, "compose.yaml"), applicationFreePort(t)
	command := `const fs=require('fs'); const text=fs.readFileSync('/fixture/read.txt','utf8'); let mode='writable'; try{fs.writeFileSync('/fixture/read.txt','unexpected')}catch(e){mode=e.code} fs.writeFileSync('/output/result.txt',text); require('http').createServer((req,res)=>res.end(mode)).listen(8080,'0.0.0.0')`
	source := fmt.Sprintf(`services:
  web:
    image: %q
    entrypoint: ['node']
    command: ['-e', %q]
    volumes:
      - {type: bind, source: ./read.txt, target: /fixture/read.txt}
      - {type: bind, source: './writable space', target: /output, read_only: false}
`, image, command)
	writeCompose := func(source string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeCompose(source)
	cfg := r03Service(root, ServiceRuntimeCustom, ServiceRoleWeb, port)
	cfg.RuntimeKind = RuntimeKindDocker
	cfg.Docker = &DockerServiceConfig{AuthorizedComposePaths: []string{path}, SelectedService: "web", DeclaredContainerPort: 8080, WritableMountSubpaths: []string{"writable space", "read.txt"}}
	cfg.Health = HealthConfig{Path: "/", ExpectedStatus: 200, StartupSeconds: 5}
	cfg.MemoryMB, cfg.CPUCores = 128, 0.5
	config := ProjectConfig{Run: processRunConfig(root), Services: []ServiceConfig{cfg}}
	id := r04Register(t, config)
	t.Cleanup(func() { _ = StopApplication(id) })
	if err := StartApplication(id, ApplicationCallbacks{}); err == nil || !strings.Contains(err.Error(), "review") {
		t.Fatalf("expected the unsaved review to block startup, got %v", err)
	}
	if err := StopApplication(id); err != nil {
		t.Fatal(err)
	}
	stored, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	cfg = stored.Config.Services[0]
	review, err := ReviewDockerService(t.Context(), cfg, stored.Config)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(fixture)
	if err != nil || len(review.BindMounts) != 2 || review.BindMounts[0] != (DockerBindMount{Source: canonical, Target: "/fixture/read.txt", ReadOnly: true}) || review.BindMounts[1].ReadOnly {
		t.Fatalf("unexpected bind review: %+v, %v", review.BindMounts, err)
	}
	cfg.Docker.ReviewFingerprint = review.Fingerprint
	if err := UpdateProjectSettings(id, stored.Config, stored.ConfigRevision); err != nil {
		t.Fatal(err)
	}
	writeCompose(strings.Replace(source, "target: /output", "target: /other", 1))
	if err := StartApplication(id, ApplicationCallbacks{}); err == nil || !strings.Contains(err.Error(), "changed since review") {
		t.Fatalf("expected changed mount target to invalidate review, got %v", err)
	}
	if err := StopApplication(id); err != nil {
		t.Fatal(err)
	}
	writeCompose(source)
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	if got := r04Get(t, serviceURL(cfg), http.StatusOK); got != "EROFS" {
		t.Fatalf("expected read-only kernel enforcement, got %q", got)
	}
	if err := StopApplication(id); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{fixture, filepath.Join(root, "writable space", "result.txt")} {
		if data, err := os.ReadFile(file); err != nil || string(data) != "disposable" {
			t.Fatalf("fixture %s: %q, %v", file, data, err)
		}
	}
}

func TestDockerOwnedVolumeSurvivesRemovalNative(t *testing.T) {
	image := os.Getenv("POORCLOUD_TEST_DOCKER")
	if image == "" {
		t.Skip("requires local Node image")
	}
	r04Reset(t)
	root := t.TempDir()
	path := filepath.Join(root, "compose.yaml")
	port := applicationFreePort(t)
	command := `const fs=require('fs'),p='/tmp/poorcloud-fixture-count';const count=fs.existsSync(p)?Number(fs.readFileSync(p))+1:1;fs.writeFileSync(p,String(count));require('http').createServer((req,res)=>res.end(String(count))).listen(8080,'0.0.0.0')`
	source := fmt.Sprintf("services:\n  web:\n    image: %q\n    entrypoint: ['node']\n    command: ['-e', %q]\n    volumes: ['data:/tmp']\nvolumes: {data: {}}\n", image, command)
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := r03Service(root, ServiceRuntimeCustom, ServiceRoleWeb, port)
	cfg.RuntimeKind = RuntimeKindDocker
	cfg.Docker = &DockerServiceConfig{AuthorizedComposePaths: []string{path}, SelectedService: "web", DeclaredContainerPort: 8080}
	cfg.Health = HealthConfig{Path: "/", ExpectedStatus: 200, StartupSeconds: 5}
	cfg.MemoryMB, cfg.CPUCores = 128, 0.5
	id := r04Register(t, ProjectConfig{Run: processRunConfig(root), Services: []ServiceConfig{cfg}})
	endpoint, err := dockerRunner(dockerCommand).endpoint(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	volume := ownedDockerVolumeName(id, []string{path}, "data")
	t.Cleanup(func() {
		_ = StopApplication(id)
		_, _ = dockerCommand(context.Background(), "--host", endpoint, "volume", "rm", "--", volume)
	})
	for _, want := range []string{"1", "2"} {
		if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
			t.Fatal(err)
		}
		registry.mu.RLock()
		d := registry.projects[id].serviceRuns[cfg.ServiceID].docker
		registry.mu.RUnlock()
		state, err := d.inspect(t.Context())
		if err != nil || len(state.Mounts) != 1 {
			t.Fatalf("volume inspection: %+v %v", state.Mounts, err)
		}
		if endpoint != d.Endpoint || volume != state.Mounts[0].Name {
			t.Fatal("unexpected owned volume identity")
		}
		if got := r04Get(t, serviceURL(cfg), http.StatusOK); got != want {
			t.Fatalf("persisted count=%q want %q", got, want)
		}
		if err := StopApplication(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := RemoveProject(id); err != nil {
		t.Fatal(err)
	}
	if _, err := dockerCommand(t.Context(), "--host", endpoint, "volume", "inspect", "--", volume); err != nil {
		t.Fatalf("project removal lost volume: %v", err)
	}
}

func testDockerOwnedBridgeNetworkNative(t *testing.T) {
	type inspectedNetwork struct {
		ID         string                     `json:"Id"`
		Name       string                     `json:"Name"`
		Driver     string                     `json:"Driver"`
		Containers map[string]json.RawMessage `json:"Containers"`
	}

	name := "poorcloud-review-" + uuid.NewString()
	review, err := ReviewDockerAction(t.Context(), "network", "", "", "", name)
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(ctx context.Context) (string, error) {
		data, err := dockerCommand(ctx, "--host", review.endpoint, "network", "ls", "--no-trunc", "--filter", "name="+name, "--format", "{{.ID}}\t{{.Name}}")
		if err != nil {
			return "", err
		}
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" {
			return "", nil
		}
		lines := strings.Split(trimmed, "\n")
		if len(lines) != 1 {
			return "", fmt.Errorf("expected one network named %q, got %d", name, len(lines))
		}
		fields := strings.Split(lines[0], "\t")
		if len(fields) != 2 || fields[1] != name || !dockerFullID.MatchString(fields[0]) {
			return "", fmt.Errorf("ambiguous or invalid network lookup for %q: %q", name, lines[0])
		}
		return fields[0], nil
	}
	object := DockerObject{Kind: "network", Name: name, Daemon: review.Daemon}
	removed, mayOwn := false, false
	t.Cleanup(func() {
		if removed || !mayOwn {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if object.ID == "" {
			id, err := lookup(ctx)
			if err != nil {
				t.Errorf("resolve exact network cleanup ID %q on daemon %q: %v", name, review.Daemon, err)
				return
			}
			if id == "" {
				return
			}
			object.ID = id
		}
		if err := dockerRunner(dockerCommand).checkActionDaemon(ctx, review.endpoint, object.Daemon); err != nil {
			t.Errorf("verify network cleanup daemon: %v", err)
			return
		}
		data, err := dockerCommand(ctx, "--host", review.endpoint, "network", "inspect", "--", object.ID)
		if err != nil {
			t.Errorf("verify network cleanup identity: %v", err)
			return
		}
		var networks []inspectedNetwork
		if err := json.Unmarshal(data, &networks); err != nil || len(networks) != 1 || networks[0].ID != object.ID || networks[0].Name != name || networks[0].Driver != "bridge" || len(networks[0].Containers) != 0 {
			t.Errorf("refusing unsafe network cleanup: identity/bridge/member verification failed: %v", err)
			return
		}
		if err := DockerResourceAction(ctx, object, "remove"); err != nil {
			t.Errorf("remove network during cleanup: %v", err)
		}
	})
	if err := executeDockerAction(t.Context(), *review); err != nil {
		mayOwn = strings.Contains(err.Error(), "Docker request interrupted")
		t.Fatal(err)
	}
	mayOwn = true
	cleanupCtx, cleanupCancel := context.WithTimeout(t.Context(), 10*time.Second)
	object.ID, err = lookup(cleanupCtx)
	cleanupCancel()
	if err != nil || object.ID == "" {
		t.Fatalf("resolve created network ID: %q, %v", object.ID, err)
	}
	inspect := func() (inspectedNetwork, error) {
		var network inspectedNetwork
		data, err := dockerCommand(t.Context(), "--host", review.endpoint, "network", "inspect", "--", object.ID)
		if err != nil {
			return network, err
		}
		var networks []inspectedNetwork
		if err := json.Unmarshal(data, &networks); err != nil {
			return network, err
		}
		if len(networks) != 1 {
			return network, fmt.Errorf("expected one inspected Docker network, got %d", len(networks))
		}
		return networks[0], nil
	}
	network, err := inspect()
	if err != nil {
		t.Fatal(err)
	}
	if network.ID != object.ID || network.Name != name || network.Driver != "bridge" || len(network.Containers) != 0 {
		t.Fatalf("unexpected created network: ID=%q driver=%q containers=%d", network.ID, network.Driver, len(network.Containers))
	}
	if _, err := ReviewDockerAction(t.Context(), "network", "", "", "", name); err == nil {
		t.Fatal("review accepted duplicate network name")
	}
	wrongDaemon := object
	wrongDaemon.Daemon = uuid.NewString()
	if err := DockerResourceAction(t.Context(), wrongDaemon, "remove"); err == nil || !strings.Contains(err.Error(), "daemon changed") {
		t.Fatalf("expected daemon-changed removal refusal, got %v", err)
	}
	if err := executeDockerAction(t.Context(), *review); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected original creation review to reject existing network, got %v", err)
	}
	if got, err := inspect(); err != nil || got.ID != object.ID {
		t.Fatalf("wrong-daemon removal changed network: ID=%q err=%v", got.ID, err)
	}
	if err := DockerResourceAction(t.Context(), object, "remove"); err != nil {
		t.Fatal(err)
	}
	removed = true
	data, err := dockerCommand(t.Context(), "--host", review.endpoint, "network", "ls", "--no-trunc", "--filter", "id="+object.ID, "--format", "{{.ID}}")
	if err != nil || len(data) != 0 {
		t.Fatalf("network remains after full-ID removal: %q, %v", data, err)
	}
}

func TestDockerOwnedPairGatewayNative(t *testing.T) {
	image := os.Getenv("POORCLOUD_TEST_DOCKER")
	if image == "" {
		t.Skip("set POORCLOUD_TEST_DOCKER to a local Node image without declared volumes")
	}
	storage := r04Reset(t)
	unrelated, checkUnrelatedRunning := newDockerLinkFixture(t, image, "")
	if err := DockerContainerAction(t.Context(), unrelated, "start"); err != nil {
		t.Fatal(err)
	}
	t.Run("owned bridge network lifecycle", testDockerOwnedBridgeNetworkNative)
	root := t.TempDir()
	path := filepath.Join(root, "compose.yaml")
	var source strings.Builder
	source.WriteString("services:\n")
	var services []ServiceConfig
	for _, role := range []ServiceRole{ServiceRoleBackend, ServiceRoleFrontend} {
		port := applicationFreePort(t)
		for len(services) != 0 && port == services[0].Port {
			port = applicationFreePort(t)
		}
		command := fmt.Sprintf(`require('http').createServer((req,res)=>res.end(%q)).listen(8080,'0.0.0.0')`, role)
		fmt.Fprintf(&source, "  %s:\n    image: %q\n    entrypoint: ['node']\n    command: ['-e', %q]\n    ports: ['127.0.0.1:%d:8080/tcp']\n", role, image, command, port)
		cfg := r03Service(root, ServiceRuntimeCustom, role, port)
		cfg.ServiceID, cfg.RuntimeKind = string(role), RuntimeKindDocker
		cfg.Docker = &DockerServiceConfig{AuthorizedComposePaths: []string{path}, SelectedService: string(role), DeclaredContainerPort: 8080}
		cfg.Health = HealthConfig{Path: "/", ExpectedStatus: 200, StartupSeconds: 5}
		cfg.MemoryMB, cfg.CPUCores = 128, 0.5
		services = append(services, cfg)
	}
	if err := os.WriteFile(path, []byte(source.String()), 0600); err != nil {
		t.Fatal(err)
	}
	id := r04Register(t, ProjectConfig{Run: processRunConfig(root), Services: services})
	if err := StartApplication(id, ApplicationCallbacks{RecoveryRetryLimit: 1}); err != nil {
		t.Fatal(err)
	}
	gateway := r04State(t, id).GatewayURL
	if got := r04Get(t, gateway, http.StatusOK); got != "frontend" {
		t.Fatalf("gateway frontend: %q", got)
	}
	if got := r04Get(t, gateway+"/api/health", http.StatusOK); got != "backend" {
		t.Fatalf("gateway backend: %q", got)
	}
	backend := r04ServiceState(t, id, "backend")
	frontend := r04ServiceState(t, id, "frontend")
	registry.mu.RLock()
	d := registry.projects[id].serviceRuns["frontend"].docker
	registry.mu.RUnlock()
	if _, err := dockerCommand(t.Context(), "--host", d.Endpoint, "container", "stop", "--time=0", d.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		state := r04ServiceState(t, id, "frontend")
		if state.RunID != frontend.RunID && state.Health == "healthy" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Docker frontend did not recover: %+v", state)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := r04ServiceState(t, id, "backend"); got.RunID != backend.RunID || got.Health != "healthy" {
		t.Fatalf("Docker frontend recovery replaced the backend: %+v", got)
	}
	if got := r04Get(t, gateway, http.StatusOK); got != "frontend" {
		t.Fatalf("gateway did not restore the frontend: %q", got)
	}
	checkUnrelatedRunning("true")
	if err := StopService(id, "frontend"); err != nil {
		t.Fatal(err)
	}
	if got := r04Get(t, gateway+"/api/health", http.StatusOK); got != "backend" {
		t.Fatalf("stopping frontend interrupted backend: %q", got)
	}
	if err := StopApplication(id); err != nil {
		t.Fatal(err)
	}
	checkUnrelatedRunning("true")
	entries, err := os.ReadDir(filepath.Join(storage, "docker-runs"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("Docker cleanup left receipts: %v, %v", entries, err)
	}
}

func TestDockerPendingCleanupBlocksPreviewRunReplacement(t *testing.T) {
	r04Reset(t)
	root := t.TempDir()
	id := r04Register(t, r04StaticConfig(t, root, false))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	registry.mu.Lock()
	p := registry.projects[id]
	p.Ctx, p.RunID, p.ProcessStatus = ctx, "failed-run", "failed"
	p.serviceRuns = map[string]*managedService{"backend": {docker: &dockerRun{}}}
	registry.mu.Unlock()
	t.Cleanup(func() {
		registry.mu.Lock()
		p.serviceRuns = nil
		registry.mu.Unlock()
	})
	if _, _, _, err := reservePreviewApplicationRun(id); err == nil || !strings.Contains(err.Error(), "Docker cleanup pending") {
		t.Fatalf("preview replaced a run with pending Docker cleanup: %v", err)
	}
	if got := r04State(t, id).RunID; got != "failed-run" {
		t.Fatalf("preview replaced the failed run: %s", got)
	}
}

func TestDockerStopClearsReceiptForMissingContainer(t *testing.T) {
	if os.Getenv("POORCLOUD_TEST_DOCKER_READ_ONLY") != "1" {
		t.Skip("set POORCLOUD_TEST_DOCKER_READ_ONLY=1 to verify absence against local Docker")
	}
	cli := dockerRunner(dockerCommand)
	endpoint, err := cli.endpoint(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	daemon, err := cli.daemonIdentity(t.Context(), endpoint)
	if err != nil {
		t.Fatal(err)
	}
	d := dockerRun{Endpoint: endpoint, Daemon: daemon, Name: "poorcloud-" + uuid.NewString(), path: filepath.Join(t.TempDir(), "receipt.json")}
	if err := d.save(); err != nil {
		t.Fatal(err)
	}
	if err := d.stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.path); !os.IsNotExist(err) {
		t.Fatalf("verified missing container left a receipt: %v", err)
	}
}
