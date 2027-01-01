package projects

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"localcloud/engine/gateway"
	"localcloud/engine/process"
)

// PreviewState is the safe Wails-facing result. It never contains an artifact
// root, storage handle, listener, PID, or executable path.
type PreviewState struct {
	ProjectID   string              `json:"projectID"`
	ServiceID   string              `json:"serviceID"`
	URL         string              `json:"url"`
	RuntimeMode string              `json:"runtimeMode"`
	Artifact    *ServiceBuildRecord `json:"artifact,omitempty"`
}

// StartPreview starts the saved build only after validating ownership and the
// captured configuration/endpoint identity. Static bytes are served by the
// artifact store; command previews use the generic service owner and health gate.
func StartPreview(ctx context.Context, projectID, serviceID string, expectedRevision int64, confirmation ...func(string) bool) (PreviewState, error) {
	var confirm func(string) bool
	if len(confirmation) != 0 {
		confirm = confirmation[0]
	}
	token, err := AcquireProjectAdmission(projectID, "service preview")
	if err != nil {
		return PreviewState{}, err
	}
	defer token.Release()
	return startPreviewAdmitted(ctx, projectID, serviceID, expectedRevision, confirm, true, token)
}

func startPreviewAdmitted(ctx context.Context, projectID, serviceID string, expectedRevision int64, confirm func(string) bool, startBackend bool, token *ProjectAdmissionToken) (_ PreviewState, resultErr error) {
	if err := ctx.Err(); err != nil {
		return PreviewState{}, err
	}
	registry.mu.RLock()
	p := registry.projects[projectID]
	if p == nil {
		registry.mu.RUnlock()
		return PreviewState{}, fmt.Errorf("project %s not found", projectID)
	}
	if expectedRevision != 0 && p.ConfigRevision != expectedRevision {
		registry.mu.RUnlock()
		return PreviewState{}, fmt.Errorf("settings changed elsewhere; reload before starting preview")
	}
	config := cloneProjectConfig(p.Config)
	configRevision := p.ConfigRevision
	projectSnapshot := cloneProject(p)
	build := p.Builds[serviceID]
	registry.mu.RUnlock()

	var selected *ServiceConfig
	for index := range config.Services {
		if config.Services[index].ServiceID == serviceID {
			selected = &config.Services[index]
		}
	}
	if selected == nil {
		return PreviewState{}, fmt.Errorf("unknown service %q", serviceID)
	}
	if selected.PreviewKind != PreviewKindStatic && selected.PreviewKind != PreviewKindCommand {
		return PreviewState{}, fmt.Errorf("service %s has no preview kind", serviceID)
	}
	if err := authorizeServiceRoot(config, *selected); err != nil {
		return PreviewState{}, err
	}
	backend, _, _, err := applicationServices(config)
	if err != nil {
		return PreviewState{}, err
	}
	endpoint, endpointSnapshot, endpointGeneration, err := serviceBuildEndpointSnapshot(&projectSnapshot, config)
	if err != nil {
		return PreviewState{}, err
	}
	if err := requireServiceBuild(serviceID, build, configRevision, endpointSnapshot, endpointGeneration); err != nil {
		return PreviewState{}, err
	}

	if !startBackend && backend != nil && backend.ServiceID != serviceID && !managedServiceAvailable(projectID, projectSnapshot.RunID, backend.ServiceID) {
		return PreviewState{}, fmt.Errorf("start the backend and wait until it is healthy before deploying %s", serviceID)
	}
	if err := checkHostAllocation("", nil, confirm); err != nil {
		return PreviewState{}, err
	}
	runID, runCtx, createdRun, err := reservePreviewApplicationRun(projectID)
	if err != nil {
		return PreviewState{}, err
	}
	if createdRun {
		context.AfterFunc(runCtx, func() { _ = stopApplicationRun(projectID, runID) })
		defer func() {
			if resultErr != nil {
				// The stop acquires admission after the failed preview releases it.
				token.Release()
				_ = stopApplicationRun(projectID, runID)
			}
		}()
	}

	startupCtx, cancel := context.WithCancel(runCtx)
	stopCancel := context.AfterFunc(ctx, cancel)
	defer stopCancel()
	done := make(chan struct{})
	registry.mu.Lock()
	p = registry.projects[projectID]
	if p == nil || p.RunID != runID || p.stopDone != nil {
		registry.mu.Unlock()
		cancel()
		return PreviewState{}, fmt.Errorf("application stopped during preview startup")
	}
	p.startupDone, p.startupCancel = done, cancel
	registry.mu.Unlock()
	defer finishApplicationStartup(projectID, runID, done, cancel)
	defer func() {
		if resultErr != nil && ctx.Err() != nil {
			resultErr = ctx.Err()
		}
	}()
	if err := ctx.Err(); err != nil {
		return PreviewState{}, err
	}
	if startBackend && backend != nil && backend.ServiceID != serviceID {
		if err := startPreviewBackend(projectID, *backend, runID, runCtx, startupCtx, endpoint); err != nil {
			return PreviewState{}, err
		}
	}

	if selected.PreviewKind == PreviewKindStatic {
		return startStaticPreview(projectID, *selected, backend, runID, runCtx, startupCtx, endpoint, build)
	}
	return startCommandPreview(projectID, *selected, runID, runCtx, startupCtx, endpoint, build)
}

func requireServiceBuild(serviceID string, build ServiceBuildRecord, revision int64, endpoint string, generation int64) error {
	if build.BuildOperationID == "" || build.ConfigRevision != revision || build.EndpointSnapshot != endpoint || build.EndpointGeneration != generation {
		return fmt.Errorf("service %s requires a current successful build", serviceID)
	}
	return nil
}

func reservePreviewApplicationRun(projectID string) (string, context.Context, bool, error) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	p := registry.projects[projectID]
	if p == nil {
		return "", nil, false, fmt.Errorf("project %s not found", projectID)
	}
	if p.startupDone != nil || p.stopDone != nil || p.ProcessStatus == "stopping" {
		return "", nil, false, fmt.Errorf("application lifecycle operation is in progress")
	}
	if p.Ctx != nil && p.Ctx.Err() == nil && p.serviceRuns != nil && p.ProcessStatus != "stopped" {
		return p.RunID, p.Ctx, false, nil
	}
	for _, run := range p.serviceRuns {
		if run.docker != nil {
			return "", nil, false, fmt.Errorf("Docker cleanup pending; stop the application before starting a preview")
		}
	}
	root := getRootContext()
	if err := root.Err(); err != nil {
		return "", nil, false, err
	}
	if p.Cancel != nil {
		p.Cancel()
	}
	runCtx, cancel := context.WithCancel(root)
	runID := "run_" + uuid.NewString()
	p.RunID, p.Ctx, p.Cancel = runID, runCtx, cancel
	p.serviceRuns = make(map[string]*managedService)
	p.Status, p.ProcessStatus, p.HealthStatus = StatusLaunching, "starting", "checking"
	p.TunnelStatus, p.TunnelURL, p.BackendEndpointURL = "DISCONNECTED", "", ""
	p.RamMB, p.CpuPercent = 0, 0
	now := time.Now()
	p.StartedAt = &now
	p.Revision++
	return runID, runCtx, true, nil
}

func startPreviewBackend(projectID string, backend ServiceConfig, runID string, runCtx, startupCtx context.Context, endpoint ServiceEndpointResolution) error {
	if managedServiceAvailable(projectID, runID, backend.ServiceID) {
		return nil
	}
	if backend.PreviewKind == PreviewKindCommand {
		p, err := SnapshotProject(projectID)
		if err != nil {
			return err
		}
		if err := checkConfiguredBuild(p, backend); err != nil {
			return err
		}
	}
	return startAndCheckService(projectID, backend, configuredServicePurpose(backend), runID, runCtx, startupCtx, endpoint, ApplicationCallbacks{})
}

func startStaticPreview(projectID string, service ServiceConfig, backend *ServiceConfig, runID string, runCtx, startupCtx context.Context, endpoint ServiceEndpointResolution, build ServiceBuildRecord) (PreviewState, error) {
	if err := startupCtx.Err(); err != nil {
		return PreviewState{}, err
	}
	registry.mu.RLock()
	p := registry.projects[projectID]
	previousRun := p.serviceRuns[service.ServiceID]
	registry.mu.RUnlock()
	if previousRun != nil && previousRun.runtimeMode != "static" && (previousRun.status == "running" || previousRun.status == "starting" || previousRun.stopping) {
		if err := stopManagedService(projectID, runID, previousRun); err != nil {
			return PreviewState{}, err
		}
	}

	key := buildKey{projectID: projectID, serviceID: service.ServiceID}
	staticArtifactRuntimes.mu.Lock()
	runtime := staticArtifactRuntimes.runtimes[key]
	var candidate *ownedStaticArtifact
	if runtime != nil {
		candidate = runtime.candidate
		if candidate == nil && runtime.current != nil && runtime.current.record == build {
			candidate = runtime.current
		}
	}
	staticArtifactRuntimes.mu.Unlock()
	if candidate == nil {
		directory, err := buildArtifactDirectory(projectID, service.ServiceID)
		if err != nil {
			return PreviewState{}, err
		}
		runtime, err = staticRuntime(key, directory)
		if err != nil {
			return PreviewState{}, err
		}
		artifact, err := process.RestoreStaticArtifact(directory, build.ArtifactID)
		if err != nil {
			return PreviewState{}, fmt.Errorf("verify saved static build for %s; rebuild it: %w", service.ServiceID, err)
		}
		candidate = &ownedStaticArtifact{artifact: *artifact, record: build}
		defer runtime.store.Discard(artifact)
	}
	if err := startupCtx.Err(); err != nil {
		return PreviewState{}, err
	}
	if candidate.record != build || candidate.artifact.ID != build.ArtifactID {
		return PreviewState{}, fmt.Errorf("service %s artifact ownership or identity changed; rebuild it", service.ServiceID)
	}

	apiPrefix := "/api"
	if endpoint.Bindings == nil && service.Role == ServiceRoleFrontend {
		apiPrefix = ""
	}
	if configEndpoint := currentEndpointConfig(projectID); configEndpoint != nil && configEndpoint.APIPrefix != "" {
		apiPrefix = configEndpoint.APIPrefix
	}

	registry.mu.RLock()
	p = registry.projects[projectID]
	currentGateway := p.gateway
	registry.mu.RUnlock()
	if currentGateway == nil {
		createdGateway, err := startStaticGateway(projectID, runID, backend, service, runtime.store, currentEndpointConfig(projectID), apiPrefix)
		if err != nil {
			return PreviewState{}, err
		}
		if err := setManagedGateway(projectID, runID, createdGateway); err != nil {
			stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = createdGateway.Stop(stopCtx)
			cancel()
			return PreviewState{}, err
		}
		currentGateway = createdGateway
	} else {
		if err := currentGateway.SetFrontendHandler(runtime.store.HandlerWithAPIPrefix(true, apiPrefix), nil); err != nil {
			return PreviewState{}, err
		}
	}

	registry.persistMu.Lock()
	registry.mu.RLock()
	p = registry.projects[projectID]
	valid := p != nil && p.RunID == runID && p.ConfigRevision == build.ConfigRevision
	if valid {
		if _, snapshot, generation, err := serviceBuildEndpointSnapshot(p, p.Config); err != nil || snapshot != build.EndpointSnapshot || generation != build.EndpointGeneration {
			valid = false
		}
	}
	registry.mu.RUnlock()
	if valid {
		valid = runtime.store.Activate(&candidate.artifact) == nil
	}
	registry.persistMu.Unlock()
	if !valid {
		registry.mu.Lock()
		if current := registry.projects[projectID]; current != nil && current.RunID == runID && current.gateway == currentGateway {
			g := current.gateway
			current.gateway, current.gatewayURL, current.gatewayPort, current.publishPort = nil, "", 0, 0
			registry.mu.Unlock()
			stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = g.Stop(stopCtx)
			cancel()
		} else {
			registry.mu.Unlock()
		}
		return PreviewState{}, fmt.Errorf("service %s preview was superseded before activation", service.ServiceID)
	}
	lease, err := runtime.store.Acquire(build.ArtifactID)
	if err != nil {
		return PreviewState{}, err
	}
	defer lease.Release()

	staticArtifactRuntimes.mu.Lock()
	runtime.current = candidate
	if runtime.candidate == candidate {
		runtime.candidate = nil
	}
	staticArtifactRuntimes.mu.Unlock()

	previewURL := currentGateway.URL()
	ctx, cancel := context.WithCancel(runCtx)
	now := time.Now()
	previewRun := &managedService{
		config: service, runID: "svc_" + uuid.NewString(), ctx: ctx, cancel: cancel,
		status: "running", health: "healthy", runtimeMode: "static", localURL: previewURL,
		startedAt: &now, limitsStatus: "not_applicable",
	}
	registry.mu.Lock()
	p = registry.projects[projectID]
	if p == nil || p.RunID != runID || p.ProcessStatus == "stopping" {
		registry.mu.Unlock()
		cancel()
		return PreviewState{}, fmt.Errorf("service %s preview was stopped during startup", service.ServiceID)
	}
	if previous := p.serviceRuns[service.ServiceID]; previous != nil && previous.runtimeMode == "static" && previous.cancel != nil {
		previous.cancel()
	}
	p.serviceRuns[service.ServiceID] = previewRun
	refreshApplicationStateLocked(p)
	registry.mu.Unlock()

	artifact := build
	return PreviewState{
		ProjectID: projectID, ServiceID: service.ServiceID, URL: previewURL,
		RuntimeMode: "static", Artifact: &artifact,
	}, nil
}

func startStaticGateway(projectID, runID string, backend *ServiceConfig, frontend ServiceConfig, store *process.StaticArtifactStore, endpoint *BackendEndpointConfig, apiPrefix string) (*gateway.Gateway, error) {
	cfg := gateway.Config{
		ListenAddress: "127.0.0.1:0", APIPrefix: apiPrefix,
		Frontend: store.HandlerWithAPIPrefix(true, apiPrefix),
	}
	if backend != nil {
		cfg.Backend = gateway.BackendTarget{ServiceID: backend.ServiceID, Address: serviceAddress(*backend), Port: backend.Port}
		cfg.BackendAvailable = func() bool { return managedServiceAvailable(projectID, runID, backend.ServiceID) }
	}
	if endpoint != nil {
		cfg.StripAPIPrefix = endpoint.StripPrefix
		cfg.AllowedOrigins = append([]string(nil), endpoint.AllowedOrigins...)
	}
	g, err := gateway.New(cfg)
	if err != nil {
		return nil, err
	}
	if err := g.Start(); err != nil {
		return nil, err
	}
	if err := g.AddAllowedHost(gatewayHost(g.URL())); err != nil {
		_ = g.Stop(context.Background())
		return nil, err
	}
	return g, nil
}

func currentEndpointConfig(projectID string) *BackendEndpointConfig {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	p := registry.projects[projectID]
	if p == nil {
		return nil
	}
	return p.Config.BackendEndpoint
}

func startCommandPreview(projectID string, service ServiceConfig, runID string, runCtx, startupCtx context.Context, endpoint ServiceEndpointResolution, build ServiceBuildRecord) (PreviewState, error) {
	if err := startupCtx.Err(); err != nil {
		return PreviewState{}, err
	}
	backend, frontend, _, err := currentApplicationServices(projectID)
	if err != nil {
		return PreviewState{}, err
	}
	needGateway := backend != nil && (frontend != nil || currentEndpointConfig(projectID) != nil && currentEndpointConfig(projectID).GatewayMode == GatewayModeGateway)
	registry.mu.RLock()
	p := registry.projects[projectID]
	existingGateway := p.gateway
	registry.mu.RUnlock()
	if needGateway && existingGateway == nil {
		g, err := startGatewayForApplication(projectID, runID, backend, frontend, currentEndpointConfig(projectID))
		if err != nil {
			return PreviewState{}, err
		}
		if err := setManagedGateway(projectID, runID, g); err != nil {
			stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = g.Stop(stopCtx)
			cancel()
			return PreviewState{}, err
		}
		existingGateway = g
	}

	if err := startAndCheckService(projectID, service, ServiceCommandPreview, runID, runCtx, startupCtx, endpoint, ApplicationCallbacks{}); err != nil {
		return PreviewState{}, err
	}
	previewURL := serviceURL(service)
	if existingGateway != nil {
		previewURL = existingGateway.URL()
	}
	artifact := build
	return PreviewState{
		ProjectID: projectID, ServiceID: service.ServiceID, URL: previewURL,
		RuntimeMode: "command", Artifact: &artifact,
	}, nil
}

func currentApplicationServices(projectID string) (*ServiceConfig, *ServiceConfig, *ServiceConfig, error) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	p := registry.projects[projectID]
	if p == nil {
		return nil, nil, nil, fmt.Errorf("project %s not found", projectID)
	}
	return applicationServices(p.Config)
}

func stopStaticPreview(projectID, serviceID string) error {
	registry.mu.RLock()
	p := registry.projects[projectID]
	if p == nil {
		registry.mu.RUnlock()
		return fmt.Errorf("project %s not found", projectID)
	}
	run := p.serviceRuns[serviceID]
	runID := p.RunID
	gatewayURL := p.gatewayURL
	registry.mu.RUnlock()
	if run == nil || run.runtimeMode != "static" {
		return fmt.Errorf("service %s has no static preview", serviceID)
	}
	if err := stopManagedService(projectID, runID, run); err != nil {
		return err
	}
	registry.mu.Lock()
	if current := registry.projects[projectID]; current != nil && current.RunID == runID {
		if current.gatewayURL == gatewayURL && current.gateway != nil {
			g := current.gateway
			current.gateway, current.gatewayURL, current.gatewayPort = nil, "", 0
			current.publishPort = 0
			registry.mu.Unlock()
			stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = g.Stop(stopCtx)
			cancel()
		} else {
			registry.mu.Unlock()
		}
	} else {
		registry.mu.Unlock()
	}
	closeStaticArtifactRuntime(projectID, serviceID)
	return nil
}
