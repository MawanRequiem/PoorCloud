package projects

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"localcloud/engine/core"
	"localcloud/engine/gateway"
	"localcloud/engine/process"
	"localcloud/engine/scanner"
	"localcloud/engine/tunnel"
)

// ServiceState is the runtime portion of a configured service. It is returned
// in ProjectState and never persisted as configuration.
type ServiceState struct {
	ServiceID   string              `json:"serviceID"`
	Role        ServiceRole         `json:"role"`
	Port        int                 `json:"port"`
	RunID       string              `json:"runID,omitempty"`
	Status      string              `json:"status"`
	Health      string              `json:"health"`
	RuntimeMode string              `json:"runtimeMode,omitempty"`
	LocalURL    string              `json:"localURL,omitempty"`
	PID         int                 `json:"pid,omitempty"`
	Artifact    *ServiceBuildRecord `json:"artifact,omitempty"`
	Error       string              `json:"error,omitempty"`
	StartedAt   *time.Time          `json:"startedAt,omitempty"`
}

// ApplicationCallbacks carries service-aware events for the Wails adapter or
// another caller. Callbacks are invoked without the registry lock held.
type ApplicationCallbacks struct {
	// Private network boundary for publication integration fixtures.
	publicProbeIO      publicBackendProbeIO
	cloudflareClient   *tunnel.CloudflareClient
	healthInterval     time.Duration // overridden by readiness fixtures
	OnLog              func(projectID, serviceID string, lines []string)
	OnResource         func(projectID, serviceID, appRunID, serviceRunID string, ramMB int64, cpuPercent float64, timestamp int64)
	OnOOM              func(projectID, serviceID string, memoryLimit int64)
	OnTunnelStatus     func(projectID, status, publicURL string, err error)
	OnLifecycle        func(projectID, serviceID, event string, data map[string]interface{})
	ConfirmHostWarning func(message string) bool // nil for unattended launches
	RecoveryRetryLimit int
	ReuseBuildsOnly    bool // unattended recovery cannot authorize a build
	BuildMissing       bool // explicitly approved setup build before startup
	retryCount         int
}

type managedService struct {
	config         ServiceConfig
	runID          string
	ctx            context.Context
	cancel         context.CancelFunc
	running        *process.RunningCommand
	docker         *dockerRun
	status         string
	health         string
	runtimeMode    string
	localURL       string
	errText        string
	startedAt      *time.Time
	stopping       bool
	ramMB          int64
	ramAvailable   bool
	cpuPercent     float64
	cpuAvailable   bool
	limitsStatus   string
	wasReady       bool
	healthySince   time.Time
	healthFailures int
	retries        int
}

// RegisterApplicationWithConfig turns the bounded scanner result into the
// persisted service model. Callers may supply a fully edited Services slice;
// when it is empty, only scanner candidates are used to create the initial
// stopped configuration.
func PrepareApplicationConfig(scan *scanner.ApplicationScanResult, cfg ProjectConfig) (ProjectConfig, error) {
	cfg = cloneProjectConfig(cfg)
	if scan == nil {
		return cfg, fmt.Errorf("application scan result cannot be nil")
	}
	if len(cfg.Services) == 0 {
		services := make([]ServiceConfig, 0, len(scan.Services))
		for _, candidate := range scan.Services {
			service := ServiceConfig{
				ServiceID:   candidate.ServiceID,
				Role:        ServiceRole(candidate.Role),
				RootDir:     candidate.RootDir,
				RuntimeKind: RuntimeKindNative,
				Runtime:     ServiceRuntime(candidate.Runtime),
				Port:        candidate.Port,
				BindAddress: "127.0.0.1",
				OutputDir:   candidate.OutputDir,
				PreviewKind: PreviewKind(candidate.PreviewKind),
				Health:      DefaultHealthConfig(),
				MemoryMB:    512,
				CPUCores:    1,
			}
			if candidate.Recipe != nil {
				service.Recipe = scannerRecipe(candidate.Recipe)
			} else {
				service.DevCommand = scannerCommand(candidate.DevCommand)
				service.BuildCommand = scannerCommand(candidate.BuildCommand)
				service.PreviewCommand = scannerCommand(candidate.PreviewCommand)
			}
			switch service.PreviewKind {
			case PreviewKindStatic:
				if service.Role == ServiceRoleBackend || service.BuildCommand == nil && (service.Recipe == nil || service.Recipe.BuildScript == "") {
					service.PreviewKind = ""
				}
			case PreviewKindCommand:
				if service.Recipe != nil {
					if service.Recipe.ID != "go" && (service.Recipe.BuildScript == "" || service.Recipe.PreviewScript == "") {
						service.PreviewKind = ""
					}
				} else if service.BuildCommand == nil || service.PreviewCommand == nil {
					service.PreviewKind = ""
				}
			}
			services = append(services, service)
		}
		cfg.Services = services
	}
	if len(cfg.Services) == 0 {
		return cfg, fmt.Errorf("application scan found no services")
	}
	workspace, err := canonicalApplicationRoot(scan.RootDir)
	if err != nil {
		return ProjectConfig{}, fmt.Errorf("resolve workspace: %w", err)
	}
	for i, selected := range cfg.AuthorizedRoots {
		root, err := canonicalApplicationRoot(selected)
		if err != nil {
			return ProjectConfig{}, fmt.Errorf("resolve authorized root: %w", err)
		}
		cfg.AuthorizedRoots[i] = root
	}
	authorizedRoots := append([]string(nil), cfg.AuthorizedRoots...)
	for i := range cfg.Services {
		service := &cfg.Services[i]
		root, err := canonicalApplicationRoot(service.RootDir)
		if err != nil {
			return ProjectConfig{}, fmt.Errorf("resolve service %s root: %w", service.ServiceID, err)
		}
		if !pathEqualOrWithin(workspace, root) && !authorizedRootContains(cfg.AuthorizedRoots, root) {
			return ProjectConfig{}, fmt.Errorf("service %s root is outside the selected workspace; select its folder explicitly", service.ServiceID)
		}
		service.RootDir = root
		authorizedRoots = append(authorizedRoots, root)
	}
	authorizedRoots = append(authorizedRoots, workspace)
	cfg.AuthorizedRoots = authorizedRoots
	if cfg.Health.Path == "" {
		cfg.Health = DefaultHealthConfig()
	}
	if cfg.Publishing.Mode == "" {
		cfg.Publishing = DefaultPublishingConfig()
	}
	if cfg.Run.ProjectPath == "" || cfg.Run.ProjectPath == scan.RootDir {
		cfg.Run.ProjectPath = workspace
	}
	if cfg.Run.ScriptName == "" {
		cfg.Run.ScriptName = "service"
		for _, service := range cfg.Services {
			if command := service.DevCommand; command != nil && len(command.Args) >= 2 && command.Args[0] == "run" && (command.Executable == "npm" || command.Executable == "bun") {
				cfg.Run.ScriptName = command.Args[1]
				break
			}
		}
	}
	if cfg.Run.Port == 0 {
		for _, service := range cfg.Services {
			if service.Role == ServiceRoleBackend || service.Role == ServiceRoleWeb {
				cfg.Run.Port = service.Port
				cfg.Run.Runtime = string(service.Runtime)
				cfg.Run.MemoryMB = service.MemoryMB
				cfg.Run.CPUCores = service.CPUCores
				break
			}
		}
	}
	if cfg.Run.Port == 0 {
		cfg.Run.Port = cfg.Services[0].Port
	}
	primary := &cfg.Services[0]
	if backend := serviceByRole(cfg.Services, ServiceRoleBackend); backend != nil {
		primary = backend
	}
	if cfg.Run.Runtime == "" {
		cfg.Run.Runtime = string(primary.Runtime)
	}
	if cfg.Run.MemoryMB == 0 {
		cfg.Run.MemoryMB = primary.MemoryMB
	}
	if cfg.Run.CPUCores == 0 {
		cfg.Run.CPUCores = primary.CPUCores
	}
	if err := cfg.NormalizeAndValidate(); err != nil {
		return ProjectConfig{}, err
	}
	return cfg, nil
}

func canonicalApplicationRoot(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("root directory is required")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

func authorizedRootContains(authorized []string, candidate string) bool {
	for _, root := range authorized {
		if pathEqualOrWithin(root, candidate) {
			return true
		}
	}
	return false
}

func RegisterApplicationWithConfig(scan *scanner.ApplicationScanResult, cfg ProjectConfig) (string, error) {
	var err error
	cfg, err = PrepareApplicationConfig(scan, cfg)
	if err != nil {
		return "", err
	}
	legacyScan := &scanner.ScanResult{Name: scan.Name, ProjectPath: cfg.Run.ProjectPath, DefaultPort: cfg.Run.Port}
	for _, service := range cfg.Services {
		if service.Role == ServiceRoleFrontend || service.Role == ServiceRoleWeb {
			legacyScan.Framework = string(service.Runtime)
			break
		}
	}
	return RegisterProjectWithConfig(legacyScan, cfg)
}

func scannerCommand(command *scanner.ServiceCommand) *StructuredCommand {
	if command == nil {
		return nil
	}
	return &StructuredCommand{Executable: command.Executable, Args: append([]string(nil), command.Args...)}
}

func scannerRecipe(recipe *scanner.RecipeCandidate) *RecipeConfig {
	if recipe == nil {
		return nil
	}
	return &RecipeConfig{
		ID:                 recipe.ID,
		DevScript:          recipe.DevScript,
		BuildScript:        recipe.BuildScript,
		PreviewScript:      recipe.PreviewScript,
		PythonImportTarget: recipe.PythonImportTarget,
		PHPDocumentRoot:    recipe.PHPDocumentRoot,
		PHPEntryPoint:      recipe.PHPEntryPoint,
		GoPackage:          recipe.GoPackage,
	}
}

func normalizeApplicationCallbacks(cb ApplicationCallbacks) ApplicationCallbacks {
	if cb.OnLog == nil {
		cb.OnLog = func(string, string, []string) {}
	}
	if cb.OnResource == nil {
		cb.OnResource = func(string, string, string, string, int64, float64, int64) {}
	}
	if cb.OnOOM == nil {
		cb.OnOOM = func(string, string, int64) {}
	}
	if cb.OnTunnelStatus == nil {
		cb.OnTunnelStatus = func(string, string, string, error) {}
	}
	if cb.OnLifecycle == nil {
		cb.OnLifecycle = func(string, string, string, map[string]interface{}) {}
	}
	return cb
}

func serviceStatesLocked(p *Project) []ServiceState {
	if p == nil || len(p.Config.Services) == 0 {
		return nil
	}
	result := make([]ServiceState, 0, len(p.Config.Services))
	for _, cfg := range p.Config.Services {
		state := ServiceState{
			ServiceID: cfg.ServiceID,
			Role:      cfg.Role,
			Port:      cfg.Port,
			Status:    "stopped",
			Health:    "unknown",
			LocalURL:  serviceURL(cfg),
		}
		if run := p.serviceRuns[cfg.ServiceID]; run != nil {
			state.RunID = run.runID
			state.Status = run.status
			state.Health = run.health
			state.RuntimeMode = run.runtimeMode
			state.LocalURL = run.localURL
			state.Error = run.errText
			state.StartedAt = cloneTime(run.startedAt)
			if run.running != nil && run.status == "running" {
				state.PID = run.running.PID
			}
		}
		state.Artifact = safelyVisibleBuildRecordLocked(p, cfg)
		result = append(result, state)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ServiceID < result[j].ServiceID })
	return result
}

func safelyVisibleBuildRecordLocked(p *Project, cfg ServiceConfig) *ServiceBuildRecord {
	record, exists := p.Builds[cfg.ServiceID]
	if !exists {
		return nil
	}
	run := p.serviceRuns[cfg.ServiceID]
	if run != nil && (run.runtimeMode == "static" || run.runtimeMode == "command") {
		return cloneBuildRecord(&record)
	}
	if cfg.PreviewKind != PreviewKindStatic {
		return nil
	}
	key := buildKey{projectID: p.ProjectID, serviceID: cfg.ServiceID}
	staticArtifactRuntimes.mu.Lock()
	runtime := staticArtifactRuntimes.runtimes[key]
	owned := runtime != nil && ((runtime.candidate != nil && runtime.candidate.record.ArtifactID == record.ArtifactID) ||
		(runtime.current != nil && runtime.current.record.ArtifactID == record.ArtifactID))
	staticArtifactRuntimes.mu.Unlock()
	if owned {
		return cloneBuildRecord(&record)
	}
	return nil
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	c := *t
	return &c
}

func gatewayStatus(p *Project) string {
	if p == nil || p.gateway == nil {
		return "stopped"
	}
	return "running"
}

func serviceByRole(services []ServiceConfig, role ServiceRole) *ServiceConfig {
	for i := range services {
		if services[i].Role == role {
			return &services[i]
		}
	}
	return nil
}

func applicationServices(cfg ProjectConfig) (backend, frontend *ServiceConfig, standalone *ServiceConfig, err error) {
	if err = cfg.NormalizeAndValidate(); err != nil {
		return nil, nil, nil, err
	}
	if len(cfg.Services) == 0 {
		return nil, nil, nil, fmt.Errorf("application has no configured services")
	}
	if s := serviceByRole(cfg.Services, ServiceRoleBackend); s != nil {
		backend = s
	}
	if s := serviceByRole(cfg.Services, ServiceRoleFrontend); s != nil {
		frontend = s
	}
	if backend == nil && frontend == nil {
		standalone = serviceByRole(cfg.Services, ServiceRoleWeb)
		if standalone == nil {
			return nil, nil, nil, fmt.Errorf("application needs a web, frontend, or backend service")
		}
		backend = standalone
	}

	return backend, frontend, standalone, nil
}

func commandForService(ctx context.Context, projectID string, cfg ServiceConfig, purpose ServiceCommandPurpose, endpoint ServiceEndpointResolution) (process.CommandConfig, error) {
	hostedPHP := cfg.Runtime == ServiceRuntimePHP && cfg.Recipe != nil && purpose != ServiceCommandBuild
	var runtimeResolution RuntimeResolution
	var err error
	if hostedPHP {
		runtimeResolution, err = resolveHostedPHPRuntime(ctx, cfg)
		purpose = ServiceCommandPreview
	} else {
		runtimeResolution, err = ResolveServiceRuntime(ctx, cfg)
	}
	if err != nil {
		return process.CommandConfig{}, err
	}
	transferred := false
	defer func() {
		if !transferred {
			if runtimeResolution.HostedPHP != nil {
				runtimeResolution.HostedPHP.Cleanup()
			}
			if runtimeResolution.Lease != nil {
				runtimeResolution.Lease.Release()
			}
		}
	}()
	if cfg.Runtime == ServiceRuntimePython && cfg.Recipe != nil && purpose != ServiceCommandBuild {
		if err := ProbePythonRuntimeForService(ctx, cfg, runtimeResolution, purpose); err != nil {
			return process.CommandConfig{}, err
		}
	}
	if cfg.Recipe != nil && cfg.Recipe.ID == "go" && purpose == ServiceCommandPreview {
		p, err := SnapshotProject(projectID)
		if err != nil {
			return process.CommandConfig{}, err
		}
		if err := checkConfiguredBuild(p, cfg); err != nil {
			return process.CommandConfig{}, err
		}
		runtimeResolution.PreviewOutputPath, err = goBuildExecutable(projectID, cfg.ServiceID, p.Builds[cfg.ServiceID].BuildOperationID)
		if err != nil {
			return process.CommandConfig{}, err
		}
	}
	command, err := CompileServiceCommand(projectID, cfg, purpose, endpoint, runtimeResolution)
	transferred = err == nil
	return command, err
}

// serviceAddress is a local address of the configured listener. Wildcard binds
// are probed on loopback; explicitly configured loopback addresses are preserved.
func serviceAddress(cfg ServiceConfig) string {
	address := strings.Trim(cfg.BindAddress, "[]")
	if address == "" || address == "0.0.0.0" {
		return "127.0.0.1"
	}
	if address == "::" {
		return "::1"
	}
	return address
}

func serviceURL(cfg ServiceConfig) string {
	u, err := process.LocalServiceURL(cfg.BindAddress, cfg.Port, cfg.PublicBindConfirmed)
	if err != nil {
		return ""
	}
	return u.String()
}

func ownsServiceLocked(p *Project, appRunID string, run *managedService) bool {
	return p != nil && p.RunID == appRunID && p.serviceRuns[run.config.ServiceID] == run
}

func aggregateResourcesLocked(p *Project) (running, healthy int) {
	p.RamMB, p.CpuPercent = 0, 0
	p.RamAvailable, p.CpuAvailable = true, true
	p.LimitsStatus = "enforced"
	for _, run := range p.serviceRuns {
		if run.status == "running" {
			running++
			if run.ramAvailable {
				p.RamMB += run.ramMB
			} else {
				p.RamAvailable = false
			}
			if run.cpuAvailable {
				p.CpuPercent += run.cpuPercent
			} else {
				p.CpuAvailable = false
			}
			if run.health == "healthy" {
				healthy++
			}
			if run.limitsStatus != "enforced" {
				p.LimitsStatus = run.limitsStatus
			}
		}
	}
	if running == 0 {
		p.RamAvailable, p.CpuAvailable = false, false
	}
	return running, healthy
}

func refreshApplicationStateLocked(p *Project) {
	if p.ProcessStatus == "stopping" || p.ProcessStatus == "stopped" {
		return
	}
	running, healthy := aggregateResourcesLocked(p)
	if running > 0 && running == len(p.Config.Services) && healthy == running {
		p.Status, p.ProcessStatus, p.HealthStatus = StatusRunning, "running", "healthy"
		p.NeedsAttention, p.AttentionReason = false, ""
	} else if running > 0 {
		p.Status, p.ProcessStatus, p.HealthStatus = StatusError, "partial", "unhealthy"
	} else {
		p.Status, p.ProcessStatus, p.HealthStatus = StatusError, "failed", "unhealthy"
	}
	p.Revision++
}

func startManagedService(projectID string, cfg ServiceConfig, purpose ServiceCommandPurpose, appRunID string, parent, startup context.Context, endpoint ServiceEndpointResolution, cb ApplicationCallbacks) (*managedService, error) {
	ctx, cancel := context.WithCancel(parent)
	run := &managedService{config: cfg, runID: "svc_" + uuid.NewString(), ctx: ctx, cancel: cancel,
		status: "starting", health: "checking", localURL: serviceURL(cfg), limitsStatus: "pending", retries: cb.retryCount}
	registry.mu.Lock()
	p := registry.projects[projectID]
	if p == nil || p.RunID != appRunID || p.ProcessStatus == "stopping" || parent.Err() != nil {
		registry.mu.Unlock()
		cancel()
		return nil, fmt.Errorf("application run was stopped or superseded")
	}
	if previous := p.serviceRuns[cfg.ServiceID]; previous != nil && (previous.status == "running" || previous.status == "starting" || previous.stopping || previous.docker != nil) {
		registry.mu.Unlock()
		cancel()
		return nil, fmt.Errorf("service %s is already active", cfg.ServiceID)
	}
	p.serviceRuns[cfg.ServiceID] = run
	if err := authorizeServiceRoot(p.Config, cfg); err != nil {
		run.status, run.health, run.errText = "failed", "unhealthy", err.Error()
		registry.mu.Unlock()
		cancel()
		return nil, err
	}
	registry.mu.Unlock()
	fail := func(err error) (*managedService, error) {
		cancel()
		registry.mu.Lock()
		if ownsServiceLocked(registry.projects[projectID], appRunID, run) {
			run.status, run.health, run.errText = "failed", "unhealthy", err.Error()
		}
		registry.mu.Unlock()
		return run, err
	}
	listener, listenErr := net.Listen("tcp", net.JoinHostPort(strings.Trim(cfg.BindAddress, "[]"), strconv.Itoa(cfg.Port)))
	if listenErr != nil {
		return fail(fmt.Errorf("service %s cannot bind port %d: %w", cfg.ServiceID, cfg.Port, listenErr))
	}
	_ = listener.Close()
	logBatch := func(_ string, data interface{}) {
		registry.mu.RLock()
		active := ownsServiceLocked(registry.projects[projectID], appRunID, run) && !run.stopping
		registry.mu.RUnlock()
		if active {
			cb.OnLog(projectID, cfg.ServiceID, data.(map[string]interface{})["lines"].([]string))
		}
	}
	if cfg.RuntimeKind == RuntimeKindDocker {
		project, err := SnapshotProject(projectID)
		if err != nil {
			return fail(err)
		}
		launchCtx, cancelLaunch := context.WithCancel(startup)
		stopLaunch := context.AfterFunc(ctx, cancelLaunch)
		docker, err := startDockerRun(launchCtx, projectID, run, project.Config, endpoint)
		stopLaunch()
		cancelLaunch()
		registry.mu.Lock()
		run.docker = docker
		if err == nil {
			now := time.Now()
			run.status, run.runtimeMode, run.limitsStatus, run.startedAt = "running", "docker", "enforced", &now
		}
		registry.mu.Unlock()
		if err != nil {
			return fail(err)
		}
		cb.OnLifecycle(projectID, cfg.ServiceID, "command-started", map[string]interface{}{"runID": appRunID, "serviceRunID": run.runID, "port": cfg.Port})
		process.StartLogPipeForService(projectID, cfg.ServiceID, run.runID, ctx, docker.logs(ctx), logBatch)
		go watchDockerRun(projectID, appRunID, run, docker, cb)
		return run, nil
	}
	command, err := commandForService(ctx, projectID, cfg, purpose, endpoint)
	if err != nil {
		return fail(err)
	}
	rc, err := process.StartCommand(ctx, command, func(event string, data interface{}) {
		payload := map[string]interface{}{"projectID": projectID, "serviceID": cfg.ServiceID, "runID": appRunID, "serviceRunID": run.runID}
		if d, ok := data.(map[string]interface{}); ok {
			for k, v := range d {
				payload[k] = v
			}
		}
		registry.mu.Lock()
		current := registry.projects[projectID]
		if !ownsServiceLocked(current, appRunID, run) || run.stopping || current.ProcessStatus == "stopping" {
			registry.mu.Unlock()
			return
		}
		retry := cb
		shouldRetry := false
		switch event {
		case "command-started":
			now := time.Now()
			run.status, run.startedAt = "running", &now
		case "command-limits":
			if status, ok := payload["status"].(string); ok {
				run.limitsStatus = status
			}
		case "command-oom":
			run.status, run.health, run.errText = "failed", "unhealthy", "service exceeded its memory limit"
			now := time.Now()
			current.LastOOMAt = &now
			refreshApplicationStateLocked(current)
		case "command-exit":
			if !run.healthySince.IsZero() && time.Since(run.healthySince) >= 10*time.Minute {
				run.retries = 0
			}
			retry.retryCount = run.retries
			shouldRetry = run.retries < retry.RecoveryRetryLimit && run.wasReady && parent.Err() == nil
			if cfg.Role == ServiceRoleBackend {
				invalidateBackendPublicHealthLocked(current)
			}
			// A direct tunnel must not outlive its owned listener.
			if current.publishPort == cfg.Port && current.publishingCancel != nil {
				current.publishingCancel()
				current.publishingCancel = nil
				revokePublicationEndpointLocked(current)
				current.TunnelStatus, current.PublishingStatus = "DISCONNECTED", "disconnected"
			}
			run.status, run.health = "failed", "unhealthy"
			if reason, ok := payload["reason"].(string); ok {
				run.errText = reason
			}
			cancel() // end this service's health/metrics workers on every exit
			refreshApplicationStateLocked(current)
			if retry.RecoveryRetryLimit > 0 && run.wasReady && run.retries >= retry.RecoveryRetryLimit && parent.Err() == nil {
				current.NeedsAttention, current.AttentionReason = true, "recovery attempts exhausted: "+cfg.ServiceID
			}
		}
		registry.mu.Unlock()
		if event == "command-oom" {
			cb.OnOOM(projectID, cfg.ServiceID, cfg.MemoryMB)
		}
		cb.OnLifecycle(projectID, cfg.ServiceID, event, payload)
		if shouldRetry {
			go retryFailedService(parent, projectID, appRunID, run, retry, false)
		}
	})
	if err != nil {
		return fail(err)
	}
	registry.mu.Lock()
	current := registry.projects[projectID]
	if !ownsServiceLocked(current, appRunID, run) || current.ProcessStatus == "stopping" || ctx.Err() != nil {
		registry.mu.Unlock()
		process.StopCommand(rc)
		cancel()
		return run, fmt.Errorf("service %s exited or application was stopped during startup", cfg.ServiceID)
	}
	run.running = rc
	registry.mu.Unlock()
	process.StartLogPipeForService(projectID, cfg.ServiceID, run.runID, ctx, rc.LogChan, logBatch)
	process.StartResourceMonitorForService(projectID, cfg.ServiceID, run.runID, ctx, rc.PID, cfg.MemoryMB, int(cfg.CPUCores*100), func(_ string, data interface{}) {
		d, ok := data.(map[string]interface{})
		if !ok {
			return
		}
		ram, rok := d["ramMB"].(int64)
		cpu, cok := d["cpuPercent"].(float64)
		cpuAvailable, _ := d["cpuAvailable"].(bool)
		ts, tok := d["timestamp"].(int64)
		if !rok || !cok || !tok {
			return
		}
		if recordManagedResource(projectID, appRunID, run, ram, cpu, cpuAvailable) {
			cb.OnResource(projectID, cfg.ServiceID, appRunID, run.runID, ram, cpu, ts)
		}
	})
	return run, nil
}

func recordManagedResource(projectID, appRunID string, run *managedService, ram int64, cpu float64, cpuAvailable bool) bool {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	p := registry.projects[projectID]
	if !ownsServiceLocked(p, appRunID, run) || p.stopDone != nil || run.stopping || run.status != "running" || run.ctx.Err() != nil {
		return false
	}
	run.ramMB, run.ramAvailable, run.cpuPercent, run.cpuAvailable = ram, true, cpu, cpuAvailable
	aggregateResourcesLocked(p)
	return true
}

func retryFailedService(ctx context.Context, projectID, runID string, failed *managedService, cb ApplicationCallbacks, unhealthy bool) {
	serviceID := failed.config.ServiceID
	for cb.retryCount < cb.RecoveryRetryLimit {
		timer := time.NewTimer(time.Duration(1<<cb.retryCount) * 500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if !WaitForProjectIdle(ctx, projectID) {
			return
		}
		token, err := AcquireProjectAdmission(projectID, "service retry")
		if err != nil {
			return
		}
		registry.mu.RLock()
		p := registry.projects[projectID]
		eligible := ownsServiceLocked(p, runID, failed) && !failed.stopping && p.stopDone == nil &&
			(!unhealthy && failed.status == "failed" || unhealthy && failed.status == "running" && failed.healthFailures >= 3)
		registry.mu.RUnlock()
		if !eligible || ctx.Err() != nil {
			token.Release()
			return
		}
		cb.retryCount++
		err = checkHostAllocation("", nil, nil)
		if unhealthy || failed.docker != nil {
			if err != nil {
				token.Release()
				cb.OnLifecycle(projectID, serviceID, "service-retry-failed", map[string]interface{}{"reason": err.Error()})
				return
			}
			if err = stopServiceAdmitted(projectID, serviceID); err != nil {
				token.Release()
				cb.OnLifecycle(projectID, serviceID, "service-retry-failed", map[string]interface{}{"reason": err.Error()})
				return
			}
			if unhealthy {
				cb.OnLifecycle(projectID, serviceID, "service-health-retry", nil)
				unhealthy = false
			}
		}
		if err == nil {
			err = startServiceAdmitted(projectID, serviceID, 0, cb, ctx, nil)
		}
		if err != nil {
			registry.mu.Lock()
			if p := registry.projects[projectID]; p != nil && p.RunID == runID && p.stopDone == nil {
				failed = p.serviceRuns[serviceID]
				if cb.retryCount == cb.RecoveryRetryLimit {
					p.NeedsAttention, p.AttentionReason = true, err.Error()
					p.Revision++
				}
			}
			registry.mu.Unlock()
		}
		token.Release()
		activity := core.Activity{ProjectID: projectID, ServiceID: serviceID, Kind: "service-retry", Status: "succeeded"}
		if err != nil {
			activity.Status = "failed"
		}
		_ = core.RecordActivity("events", activity)
		if err == nil || failed == nil {
			return
		}
		cb.OnLifecycle(projectID, serviceID, "service-retry-failed", map[string]interface{}{"reason": err.Error()})
	}
}

func waitForServiceHealth(ctx context.Context, cfg ServiceConfig) error {
	health := cfg.Health
	if err := health.NormalizeAndValidate(); err != nil {
		return err
	}
	target, err := process.LocalHealthURL(cfg.BindAddress, cfg.Port, cfg.PublicBindConfirmed, health.Path)
	if err != nil {
		return err
	}
	deadline := time.Duration(health.StartupSeconds) * time.Second
	probeCtx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, Timeout: 1500 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var last string
	probe := func() bool {
		req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, target, nil)
		if err != nil {
			last = err.Error()
			return false
		}
		resp, err := client.Do(req)
		if err != nil {
			last = err.Error()
			return false
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if resp.StatusCode != health.ExpectedStatus {
			last = fmt.Sprintf("health endpoint returned HTTP %d", resp.StatusCode)
			return false
		}
		return true
	}
	if probe() {
		return nil
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-probeCtx.Done():
			if last == "" {
				last = probeCtx.Err().Error()
			}
			return fmt.Errorf("service %s did not become healthy: %s", cfg.ServiceID, last)
		case <-ticker.C:
			if probe() {
				return nil
			}
		}
	}
}

func startServiceHealthMonitor(projectID, appRunID string, run *managedService, cb ApplicationCallbacks) {
	cfg := run.config
	interval := cb.healthInterval
	if interval == 0 {
		interval = 5 * time.Second
	}
	process.StartHealthProbeForService(projectID, cfg.ServiceID, run.runID, run.ctx, cfg.Port, process.HealthProbeConfig{
		Address: cfg.BindAddress, Path: cfg.Health.Path, ExpectedStatus: cfg.Health.ExpectedStatus,
		StartupSeconds: cfg.Health.StartupSeconds, Interval: interval, PublicBindConfirmed: cfg.PublicBindConfirmed,
	}, func(alive bool) {
		registry.mu.Lock()
		p := registry.projects[projectID]
		if !ownsServiceLocked(p, appRunID, run) || run.stopping || run.ctx.Err() != nil || run.status != "running" {
			registry.mu.Unlock()
			return
		}
		if alive {
			run.health = "healthy"
			if run.healthySince.IsZero() {
				run.healthySince = time.Now()
			}
			run.healthFailures = 0
		} else {
			run.health = "unhealthy"
			if !run.healthySince.IsZero() && time.Since(run.healthySince) >= 10*time.Minute {
				run.retries = 0
			}
			run.healthySince = time.Time{}
			run.healthFailures++
		}
		if p.startupDone == nil {
			refreshApplicationStateLocked(p)
		}
		var retryCtx context.Context
		retries := run.retries
		if cb.RecoveryRetryLimit > 0 && run.healthFailures == 3 {
			if retries < cb.RecoveryRetryLimit {
				retryCtx = p.Ctx
			} else {
				p.NeedsAttention, p.AttentionReason = true, "service remained unhealthy after recovery attempts: "+cfg.ServiceID
				p.Revision++
			}
		}
		registry.mu.Unlock()
		if retryCtx != nil {
			retry := cb
			retry.retryCount = retries
			// Pending retries recheck health and run ownership before stopping.
			go retryFailedService(retryCtx, projectID, appRunID, run, retry, true)
		}
	})
}

func managedServiceAvailable(projectID, appRunID, serviceID string) bool {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	p := registry.projects[projectID]
	if p == nil || p.RunID != appRunID {
		return false
	}
	run := p.serviceRuns[serviceID]
	return run != nil && run.status == "running" && run.health == "healthy" && !run.stopping && run.ctx.Err() == nil
}

func startGatewayForApplication(projectID, runID string, backend, frontend *ServiceConfig, endpoint *BackendEndpointConfig) (*gateway.Gateway, error) {
	if backend == nil {
		return nil, fmt.Errorf("backend service is required for gateway mode")
	}
	cfg := gateway.Config{
		ListenAddress: "127.0.0.1:0",
		APIPrefix:     "/api",
		Backend:       gateway.BackendTarget{ServiceID: backend.ServiceID, Address: serviceAddress(*backend), Port: backend.Port},
	}
	cfg.BackendAvailable = func() bool { return managedServiceAvailable(projectID, runID, backend.ServiceID) }
	if endpoint != nil {
		cfg.APIPrefix = endpoint.APIPrefix
		cfg.StripAPIPrefix = endpoint.StripPrefix
		cfg.AllowedOrigins = append([]string(nil), endpoint.AllowedOrigins...)
	}
	if frontend != nil {
		cfg.FrontendAvailable = func() bool { return managedServiceAvailable(projectID, runID, frontend.ServiceID) }
		cfg.FrontendTarget = &gateway.BackendTarget{ServiceID: frontend.ServiceID, Address: serviceAddress(*frontend), Port: frontend.Port}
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

func gatewayHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

func setManagedGateway(projectID, runID string, g *gateway.Gateway) error {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	p := registry.projects[projectID]
	if p == nil || p.RunID != runID || p.ProcessStatus == "stopping" || p.Ctx.Err() != nil {
		return fmt.Errorf("application run was superseded")
	}
	p.gateway = g
	p.gatewayURL = g.URL()
	if addr := g.Addr(); addr != "" {
		if _, port, err := net.SplitHostPort(addr); err == nil {
			_, _ = fmt.Sscanf(port, "%d", &p.gatewayPort)
		}
	}
	return nil
}

func stopManagedRuntime(projectID, runID string) error {
	registry.mu.Lock()
	p := registry.projects[projectID]
	if p == nil || p.RunID != runID {
		registry.mu.Unlock()
		return nil
	}
	g := p.gateway
	services := make([]*managedService, 0, len(p.serviceRuns))
	for _, run := range p.serviceRuns {
		services = append(services, run)
	}
	p.gateway, p.gatewayURL, p.gatewayPort, p.publishPort, p.BackendEndpointURL = nil, "", 0, 0, ""
	registry.mu.Unlock()
	if g != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = g.Stop(ctx)
		cancel()
	}
	sort.SliceStable(services, func(i, j int) bool {
		return services[i].config.Role == ServiceRoleFrontend && services[j].config.Role != ServiceRoleFrontend
	})
	var stopErr error
	for _, run := range services {
		stopErr = errors.Join(stopErr, stopManagedService(projectID, runID, run))
	}
	return stopErr
}

func stopManagedService(projectID, appRunID string, run *managedService) error {
	registry.mu.Lock()
	if !ownsServiceLocked(registry.projects[projectID], appRunID, run) {
		registry.mu.Unlock()
		return nil
	}
	run.stopping = true
	if run.config.Role == ServiceRoleBackend {
		invalidateBackendPublicHealthLocked(registry.projects[projectID])
	}
	rc, docker := run.running, run.docker
	registry.mu.Unlock()
	run.cancel()
	var stopErr error
	if docker != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		stopErr = docker.stop(ctx)
		cancel()
	} else {
		process.StopCommand(rc)
	}
	process.StopHealthProbeForService(projectID, run.config.ServiceID)
	process.StopMonitorForService(projectID, run.config.ServiceID)
	process.StopLogPipeForService(projectID, run.config.ServiceID)
	registry.mu.Lock()
	run.status, run.health, run.running, run.stopping = "stopped", "unknown", nil, false
	if stopErr == nil {
		run.docker = nil
		run.errText = ""
	} else {
		run.status, run.health, run.errText = "failed", "unhealthy", stopErr.Error()
	}
	if p := registry.projects[projectID]; ownsServiceLocked(p, appRunID, run) {
		refreshApplicationStateLocked(p)
		if stopErr != nil {
			p.NeedsAttention, p.AttentionReason = true, "Docker cleanup unverified: "+stopErr.Error()
		}
	}
	registry.mu.Unlock()
	return stopErr
}

func markApplicationFailed(projectID, runID, message string) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if p := registry.projects[projectID]; p != nil && p.RunID == runID && p.ProcessStatus != "stopping" && p.ProcessStatus != "stopped" {
		refreshApplicationStateLocked(p)
		p.NeedsAttention, p.AttentionReason = true, message
	}
}

// StartApplication runs one web/frontend/backend service or an ordered pair.
// The short reservation below excludes concurrent config changes and starts;
// process startup, health checks and cleanup never hold persistence/state locks.
func StartApplication(projectID string, cb ApplicationCallbacks) error {
	return startApplication(projectID, 0, cb, nil)
}

func startApplication(projectID string, expectedRevision int64, cb ApplicationCallbacks, operationContext context.Context) error {
	return startApplicationWithPublication(projectID, expectedRevision, cb, operationContext, false)
}

func startApplicationWithPublication(projectID string, expectedRevision int64, cb ApplicationCallbacks, operationContext context.Context, publish bool) error {
	token, err := AcquireProjectAdmission(projectID, "application start")
	if err != nil {
		return err
	}
	defer token.Release()
	return startApplicationAdmitted(projectID, expectedRevision, cb, operationContext, publish)
}

// The caller holds project admission throughout startup.
func startApplicationAdmitted(projectID string, expectedRevision int64, cb ApplicationCallbacks, operationContext context.Context, publish bool) error {
	cb = normalizeApplicationCallbacks(cb)
	if err := checkHostAllocation("", nil, cb.ConfirmHostWarning); err != nil {
		return err
	}
	if operationContext != nil && operationContext.Err() != nil {
		return operationContext.Err()
	}
	registry.persistMu.Lock()
	registry.mu.Lock()
	p := registry.projects[projectID]
	if p == nil {
		registry.mu.Unlock()
		registry.persistMu.Unlock()
		return fmt.Errorf("project %s not found", projectID)
	}
	if expectedRevision != 0 && p.ConfigRevision != expectedRevision {
		registry.mu.Unlock()
		registry.persistMu.Unlock()
		return fmt.Errorf("settings changed elsewhere; reload before starting")
	}
	if p.startupDone != nil || p.stopDone != nil || p.gateway != nil {
		registry.mu.Unlock()
		registry.persistMu.Unlock()
		return fmt.Errorf("application is active; stop it before starting again, or start an individual stopped service")
	}
	for _, run := range p.serviceRuns {
		if run.status == "running" || run.status == "starting" || run.stopping || run.docker != nil {
			registry.mu.Unlock()
			registry.persistMu.Unlock()
			return fmt.Errorf("application still has active services or Docker cleanup pending; stop it before starting again")
		}
	}
	if p.Running != nil {
		registry.mu.Unlock()
		registry.persistMu.Unlock()
		return fmt.Errorf("legacy project process is still active")
	}
	config := cloneProjectConfig(p.Config)
	backend, frontend, _, err := applicationServices(config)
	if err == nil {
		err = validateApplicationTopology(config, backend, frontend)
	}
	if err == nil {
		err = checkApplicationPortsLocked(projectID, config.Services)
	}
	if err != nil {
		registry.mu.Unlock()
		registry.persistMu.Unlock()
		return err
	}
	if frontend == nil && backend != nil && backend.Role == ServiceRoleWeb && backend.PreviewKind == PreviewKindStatic {
		frontend, backend = backend, nil
	}
	processFrontend := frontend
	if processFrontend != nil && processFrontend.PreviewKind == PreviewKindStatic {
		processFrontend = nil
	}
	isDirectPublicBackendWithFrontend := backend != nil && frontend != nil && config.BackendEndpoint != nil &&
		config.BackendEndpoint.Mode == EndpointModeTunnel && config.Publishing.Target == PublicationTargetAPI
	if isDirectPublicBackendWithFrontend && !publish {
		registry.mu.Unlock()
		registry.persistMu.Unlock()
		return fmt.Errorf("this frontend requires a public backend; use Publish API to start the backend and verify its public endpoint before starting the frontend")
	}
	decision, err := resolveEndpoints(config, endpointRuntime{})
	if err == nil && processFrontend != nil && !isDirectPublicBackendWithFrontend {
		_, err = decision.ServiceBindings(config, false)
	}
	var buildServices []string
	for _, service := range []*ServiceConfig{backend, frontend} {
		if err != nil || service == nil || service.PreviewKind == "" || (service == frontend && isDirectPublicBackendWithFrontend) {
			continue
		}
		if buildErr := checkConfiguredBuild(p, *service); buildErr != nil {
			if cb.BuildMissing && !publish {
				buildServices = append(buildServices, service.ServiceID)
			} else {
				err = buildErr
			}
		}
	}
	if err != nil {
		registry.mu.Unlock()
		registry.persistMu.Unlock()
		return err
	}
	root := getRootContext()
	if err := root.Err(); err != nil {
		registry.mu.Unlock()
		registry.persistMu.Unlock()
		return err
	}
	if p.Cancel != nil {
		p.Cancel()
	}
	runCtx, cancel := context.WithCancel(root)
	startupCtx, startupCancel := context.WithCancel(runCtx)
	runID := "run_" + uuid.NewString()
	done := make(chan struct{})
	p.RunID, p.Ctx, p.Cancel, p.startupDone, p.startupCancel = runID, runCtx, cancel, done, startupCancel
	p.serviceRuns = make(map[string]*managedService)
	p.Status, p.ProcessStatus, p.HealthStatus = StatusLaunching, "starting", "checking"
	p.TunnelStatus, p.TunnelURL, p.BackendEndpointURL = "DISCONNECTED", "", ""
	p.RamMB, p.CpuPercent = 0, 0
	p.RamAvailable, p.CpuAvailable = false, false
	p.PublishingStatus = string(config.Publishing.Mode)
	now := time.Now()
	p.StartedAt = &now
	p.Revision++
	primary := backend
	if primary == nil {
		primary = frontend
	}
	p.RunConfig.ProjectPath, p.RunConfig.Port = primary.RootDir, primary.Port
	p.RunConfig.MemoryMB, p.RunConfig.CPUCores, p.RunConfig.Runtime = primary.MemoryMB, primary.CPUCores, string(primary.Runtime)
	p.publishPort = primary.Port
	configRevision := p.ConfigRevision
	registry.mu.Unlock()
	registry.persistMu.Unlock()
	defer finishApplicationStartup(projectID, runID, done, startupCancel)
	if operationContext != nil {
		cancelDone := make(chan struct{})
		stopCancel := context.AfterFunc(operationContext, func() {
			cancel()
			close(cancelDone)
		})
		defer func() {
			if !stopCancel() {
				<-cancelDone
			}
		}()
	}
	context.AfterFunc(runCtx, func() { _ = stopApplicationRun(projectID, runID) })
	fail := func(err error) error { markApplicationFailed(projectID, runID, err.Error()); return err }
	endpointResolution := ServiceEndpointResolution{}
	if frontend != nil && !isDirectPublicBackendWithFrontend {
		endpointResolution, err = decision.ServiceBindings(config, false)
		if err != nil {
			return fail(err)
		}
	}
	for _, serviceID := range buildServices {
		if err := startupCtx.Err(); err != nil {
			return fail(err)
		}
		build, err := BuildService(projectID, serviceID, configRevision)
		if err == nil {
			err = WaitForProjectOperation(startupCtx, build.ID)
		}
		if err != nil {
			return fail(fmt.Errorf("build service %s: %w", serviceID, err))
		}
	}
	if err := dockerRunner(dockerCommand).startDockerLinks(startupCtx, projectID, config.DockerLinks); err != nil {
		return fail(err)
	}
	// 1. Start backend and check local health
	if backend != nil {
		if err = startAndCheckService(projectID, *backend, configuredServicePurpose(*backend), runID, runCtx, startupCtx, endpointResolution, cb); err != nil {
			return fail(err)
		}
	}

	if isDirectPublicBackendWithFrontend {
		// A gateway-scoped API needs its backend route before public probing;
		// the frontend remains unavailable until its public binding is verified.
		if config.BackendEndpoint.GatewayMode == GatewayModeGateway {
			g, err := startGatewayForApplication(projectID, runID, backend, processFrontend, config.BackendEndpoint)
			if err != nil {
				return fail(err)
			}
			if err := setManagedGateway(projectID, runID, g); err != nil {
				_ = g.Stop(context.Background())
				return fail(err)
			}
			registry.mu.Lock()
			if current := registry.projects[projectID]; current != nil && current.RunID == runID {
				current.publishPort = current.gatewayPort
			}
			registry.mu.Unlock()
		}
		// R06-12: Sequence: backend -> local health -> API tunnel -> connector + public health -> endpoint snapshot -> frontend -> local gateway.
		ready := make(chan struct{}, 1)
		ready <- struct{}{}
		if err = startApplicationPublishing(projectID, runID, ready, cb); err != nil {
			return fail(fmt.Errorf("start API tunnel failed: %w", err))
		}
		publication, err := SnapshotProject(projectID)
		if err != nil {
			return fail(err)
		}
		publicationGeneration := publication.PublicationGeneration
		// Wait for connector + public health with 60s deadline
		tunnelDeadline := time.After(60 * time.Second)
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		published := false
		for !published {
			select {
			case <-startupCtx.Done():
				return fail(fmt.Errorf("startup canceled while waiting for public API readiness"))
			case <-tunnelDeadline:
				return fail(fmt.Errorf("API publication timed out waiting for public health"))
			case <-ticker.C:
				snap, snapErr := SnapshotProject(projectID)
				if snapErr != nil || snap.RunID != runID {
					return fail(fmt.Errorf("application run superseded"))
				}
				if snap.PublicationGeneration != publicationGeneration || snap.publishingCancel == nil || snap.PublishingStatus == "stopped" {
					return fail(fmt.Errorf("API publication was stopped or replaced before frontend startup"))
				}
				if snap.PublishingStatus == "failed" {
					return fail(fmt.Errorf("API tunnel publication failed"))
				}
				if snap.PublishingStatus == "connected" && snap.TunnelURL != "" && snap.PublicHealth.Status == "healthy" {
					published = true
				}
			}
		}

		// Take endpoint snapshot with the verified public URL
		snap, err := SnapshotProject(projectID)
		if err != nil {
			return fail(err)
		}
		if snap.PublicationGeneration != publicationGeneration || snap.publishingCancel == nil {
			return fail(fmt.Errorf("API publication was stopped or replaced before frontend startup"))
		}
		pubDecision, err := resolveProjectEndpoints(snap)
		if err != nil {
			return fail(err)
		}
		endpointResolution, err = pubDecision.ServiceBindings(config, false)
		if err != nil {
			return fail(err)
		}

		// Production builds using a public API must use the verified endpoint.
		if frontend.PreviewKind != "" && !cb.ReuseBuildsOnly {
			if err := buildPublicationFrontend(startupCtx, projectID, *frontend, expectedRevision); err != nil {
				return fail(err)
			}
		}
		if err := startConfiguredFrontend(projectID, *frontend, backend, runID, runCtx, startupCtx, endpointResolution, cb); err != nil {
			return fail(fmt.Errorf("frontend failed to start: %w", err))
		}

		// Local gateway runs last in the sequence
		needGateway := backend != nil && processFrontend != nil && config.BackendEndpoint.GatewayMode != GatewayModeGateway
		if needGateway {
			if startupCtx.Err() != nil {
				return fail(startupCtx.Err())
			}
			g, gatewayErr := startGatewayForApplication(projectID, runID, backend, frontend, config.BackendEndpoint)
			if gatewayErr != nil {
				return fail(gatewayErr)
			}
			if err = setManagedGateway(projectID, runID, g); err != nil {
				_ = g.Stop(context.Background())
				return fail(err)
			}
		}
	} else {
		needGateway := backend != nil && (processFrontend != nil || config.BackendEndpoint != nil && config.BackendEndpoint.GatewayMode == GatewayModeGateway)
		if needGateway {
			if startupCtx.Err() != nil {
				return fail(startupCtx.Err())
			}
			g, gatewayErr := startGatewayForApplication(projectID, runID, backend, frontend, config.BackendEndpoint)
			if gatewayErr != nil {
				return fail(gatewayErr)
			}
			if err = setManagedGateway(projectID, runID, g); err != nil {
				_ = g.Stop(context.Background())
				return fail(err)
			}
		}
		if frontend != nil {
			if err := startConfiguredFrontend(projectID, *frontend, backend, runID, runCtx, startupCtx, endpointResolution, cb); err != nil {
				return fail(err)
			}
		}
	}
	registry.mu.Lock()
	p = registry.projects[projectID]
	if p == nil || p.RunID != runID || p.ProcessStatus == "stopping" || startupCtx.Err() != nil {
		registry.mu.Unlock()
		return fmt.Errorf("application startup was canceled")
	}
	refreshApplicationStateLocked(p)
	if p.ProcessStatus != "running" {
		registry.mu.Unlock()
		return fail(fmt.Errorf("a service exited before the application became ready"))
	}
	if p.gateway != nil && publishThroughGateway(config, frontend != nil) {
		p.publishPort = p.gatewayPort
	}
	if config.BackendEndpoint == nil || config.BackendEndpoint.Mode != EndpointModeTunnel {
		p.BackendEndpointURL = endpointResolution.BrowserURL
	}
	gatewayURL := p.gatewayURL
	registry.mu.Unlock()
	cb.OnLifecycle(projectID, "", "application-ready", map[string]interface{}{"runID": runID, "gatewayURL": gatewayURL})

	return nil
}

func checkConfiguredBuild(p *Project, service ServiceConfig) error {
	_, endpoint, generation, err := serviceBuildEndpointSnapshot(p, p.Config)
	if err != nil {
		return err
	}
	return requireServiceBuild(service.ServiceID, p.Builds[service.ServiceID], p.ConfigRevision, endpoint, generation)
}

func configuredServicePurpose(service ServiceConfig) ServiceCommandPurpose {
	if service.PreviewKind == PreviewKindCommand {
		return ServiceCommandPreview
	}
	return ServiceCommandDev
}

func startConfiguredFrontend(projectID string, service ServiceConfig, backend *ServiceConfig, runID string, runCtx, startupCtx context.Context, endpoint ServiceEndpointResolution, cb ApplicationCallbacks) error {
	if service.PreviewKind == "" {
		return startAndCheckService(projectID, service, ServiceCommandDev, runID, runCtx, startupCtx, endpoint, cb)
	}
	p, err := SnapshotProject(projectID)
	if err != nil {
		return err
	}
	if err := checkConfiguredBuild(p, service); err != nil {
		return err
	}
	if service.PreviewKind == PreviewKindStatic {
		_, err := startStaticPreview(projectID, service, backend, runID, runCtx, startupCtx, endpoint, p.Builds[service.ServiceID])
		return err
	}
	return startAndCheckService(projectID, service, ServiceCommandPreview, runID, runCtx, startupCtx, endpoint, cb)
}

func validateApplicationTopology(config ProjectConfig, backend, frontend *ServiceConfig) error {
	endpoint := config.BackendEndpoint
	if endpoint != nil && endpoint.Mode == EndpointModeTunnel && backend == nil {
		return fmt.Errorf("tunnel backend mode requires a managed backend service")
	}
	_, err := resolveEndpoints(config, endpointRuntime{})
	return err
}

func checkApplicationPortsLocked(projectID string, services []ServiceConfig) error {
	for id, other := range registry.projects {
		if id == projectID {
			continue
		}
		for _, service := range services {
			if other.ProcessStatus == "starting" {
				for _, pending := range other.Config.Services {
					if pending.Port == service.Port {
						return fmt.Errorf("port %d is reserved by project %s", service.Port, id)
					}
				}
			}
			for _, run := range other.serviceRuns {
				if run.config.Port == service.Port && (run.status == "running" || run.status == "starting" || run.stopping) {
					return fmt.Errorf("port %d is in use by project %s", service.Port, id)
				}
			}
			if other.Running != nil && other.RunConfig.Port == service.Port {
				return fmt.Errorf("port %d is in use by project %s", service.Port, id)
			}
		}
	}
	return nil
}

func (run dockerRunner) startDockerLinks(ctx context.Context, projectID string, links []DockerLink) error {
	if !slices.ContainsFunc(links, func(link DockerLink) bool { return link.StartWithProject }) {
		return nil
	}
	dockerLinkMu.Lock()
	defer dockerLinkMu.Unlock()

	project, err := SnapshotProject(projectID)
	if err != nil {
		return err
	}
	for _, link := range links {
		if !link.StartWithProject {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		persisted := slices.ContainsFunc(project.Config.DockerLinks, func(current DockerLink) bool {
			return current.Daemon == link.Daemon && current.ContainerID == link.ContainerID && current.StartWithProject
		})
		object := DockerObject{Kind: "container", Daemon: link.Daemon, ID: link.ContainerID, Name: link.Name}
		if !persisted || dockerLinkCount(object) != 1 {
			return fmt.Errorf("Docker link changed or is not exclusive; refresh project configuration")
		}
		endpoint, err := run.inspectDockerActionContainer(ctx, object)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := run(ctx, "--host", endpoint, "container", "start", object.ID); err != nil {
			return err
		}
	}
	return nil
}

func startAndCheckService(projectID string, config ServiceConfig, purpose ServiceCommandPurpose, appRunID string, runCtx, startupCtx context.Context, endpoint ServiceEndpointResolution, cb ApplicationCallbacks) error {
	cb = normalizeApplicationCallbacks(cb)
	if err := startupCtx.Err(); err != nil {
		return err
	}
	run, err := startManagedService(projectID, config, purpose, appRunID, runCtx, startupCtx, endpoint, cb)
	if err != nil {
		return err
	}
	probeCtx, cancel := context.WithCancel(startupCtx)
	stopExitCancel := context.AfterFunc(run.ctx, cancel)
	err = waitForServiceHealth(probeCtx, config)
	stopExitCancel()
	cancel()
	if err != nil {
		failServiceStartup(projectID, appRunID, run, startupCtx, err)
		return err
	}
	registry.mu.Lock()
	p := registry.projects[projectID]
	active := ownsServiceLocked(p, appRunID, run) && run.ctx.Err() == nil && startupCtx.Err() == nil && p.ProcessStatus != "stopping" && run.status == "running"
	if active {
		run.health, run.wasReady = "healthy", true
		run.healthySince = time.Now()
		if purpose == ServiceCommandPreview {
			run.runtimeMode = "command"
		}
	}
	registry.mu.Unlock()
	if !active {
		err := fmt.Errorf("service %s stopped during startup", config.ServiceID)
		failServiceStartup(projectID, appRunID, run, startupCtx, err)
		return err
	}
	startServiceHealthMonitor(projectID, appRunID, run, cb)
	return nil
}

func failServiceStartup(projectID, runID string, run *managedService, startup context.Context, err error) {
	stopManagedService(projectID, runID, run)
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if p := registry.projects[projectID]; startup.Err() == nil && ownsServiceLocked(p, runID, run) && p.ProcessStatus != "stopping" {
		run.status, run.health, run.errText = "failed", "unhealthy", err.Error()
		refreshApplicationStateLocked(p)
	}
}

func finishApplicationStartup(projectID, runID string, done chan struct{}, cancel context.CancelFunc) {
	cancel()
	registry.mu.Lock()
	if p := registry.projects[projectID]; p != nil && p.RunID == runID && p.startupDone == done {
		p.startupDone, p.startupCancel = nil, nil
	}
	close(done)
	registry.mu.Unlock()
}

func gatewayURLForProject(projectID string) string {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	if p := registry.projects[projectID]; p != nil {
		return p.gatewayURL
	}
	return ""
}

func startApplicationPublishing(projectID, runID string, ready <-chan struct{}, cb ApplicationCallbacks) error {
	p, err := SnapshotProject(projectID)
	if err != nil {
		return err
	}
	registry.mu.Lock()
	current := registry.projects[projectID]
	if current == nil || current.RunID != runID || current.ProcessStatus == "stopping" || current.Ctx.Err() != nil {
		registry.mu.Unlock()
		return fmt.Errorf("application run was stopped or superseded")
	}
	if current.publishingCancel != nil {
		current.publishingCancel()
	}
	revokePublicationEndpointLocked(current)
	current.PublicationGeneration++
	p.PublicationGeneration = current.PublicationGeneration
	p.Ctx, current.publishingCancel = context.WithCancel(current.Ctx)
	registry.mu.Unlock()

	if p.publishPort == 0 {
		backendPort := p.RunConfig.Port
		hasFrontend := false
		for _, svc := range p.Config.Services {
			if svc.Role == ServiceRoleFrontend {
				hasFrontend = true
			}
			if svc.Role == ServiceRoleBackend || svc.Role == ServiceRoleWeb {
				backendPort = svc.Port
			}
		}
		p.publishPort = backendPort
		if p.gatewayPort > 0 && publishThroughGateway(p.Config, hasFrontend) {
			p.publishPort = p.gatewayPort
		}
		p.RunConfig.Port = backendPort
	}
	// A standalone immutable website is served by its gateway, not the
	// configured service port (there is no child listener for static bytes).
	if p.Config.Publishing.Target == PublicationTargetSite && p.gatewayPort > 0 {
		for _, service := range p.Config.Services {
			if service.PreviewKind == PreviewKindStatic {
				p.publishPort = p.gatewayPort
				break
			}
		}
	}
	if p.Config.Publishing.Mode == PublishingModeOff && p.Config.BackendEndpoint != nil && p.Config.BackendEndpoint.Mode == EndpointModeTunnel {
		if p.Config.BackendEndpoint.TunnelMode == TunnelModeNamed {
			p.Config.Publishing.Mode = PublishingModeNamed
		} else {
			p.Config.Publishing.Mode = PublishingModeTemporary
		}
	}
	registry.mu.Lock()
	current = registry.projects[projectID]
	if current == nil || current.RunID != runID || current.PublicationGeneration != p.PublicationGeneration || p.Ctx.Err() != nil {
		registry.mu.Unlock()
		return fmt.Errorf("publication was stopped or replaced")
	}
	current.publishPort = p.publishPort
	current.PublishingStatus, current.TunnelStatus = "connecting", "CONNECTING"
	if p.Config.Publishing.Mode == PublishingModeNamed {
		if err := setPublicationEndpointLocked(current, "https://"+p.Config.Publishing.Hostname); err != nil {
			current.publishingCancel()
			current.publishingCancel = nil
			registry.mu.Unlock()
			return err
		}
	}
	registry.mu.Unlock()
	startPublishingWithIO(p, ready, cb.OnTunnelStatus, cb.publicProbeIO, cb.cloudflareClient)
	return nil
}

// StopApplication stops public ingress, the gateway, and all service
// processes in dependency order. Remote named resources are preserved.
func StopApplication(projectID string) error {
	registry.mu.RLock()
	p := registry.projects[projectID]
	if p == nil {
		registry.mu.RUnlock()
		return fmt.Errorf("project %s not found", projectID)
	}
	runID := p.RunID
	registry.mu.RUnlock()
	return stopApplicationRun(projectID, runID)
}

type applicationStop struct {
	done           chan struct{}
	admissionReady chan struct{}
	err            error
}

func stopApplicationRun(projectID, runID string) error {
	return stopApplicationRunAdmitted(projectID, runID, nil)
}

func stopApplicationRunAdmitted(projectID, runID string, admission *ProjectAdmissionToken) error {
	registry.mu.Lock()
	p := registry.projects[projectID]
	if p == nil {
		registry.mu.Unlock()
		return fmt.Errorf("project %s not found", projectID)
	}
	if p.RunID != runID {
		registry.mu.Unlock()
		return nil
	}
	// A context cancellation callback may arrive after an explicit stop has
	// finished. Do not start a second stop operation for that completed run.
	if p.ProcessStatus == "stopped" && p.startupDone == nil && p.gateway == nil {
		registry.mu.Unlock()
		return nil
	}
	if stop := p.stopDone; stop != nil {
		if admission != nil {
			select {
			case stop.admissionReady <- struct{}{}:
			default:
			}
		}
		registry.mu.Unlock()
		<-stop.done
		return stop.err
	}
	stop := &applicationStop{done: make(chan struct{}), admissionReady: make(chan struct{}, 1)}
	p.stopDone = stop
	p.ProcessStatus, p.Status = "stopping", StatusLaunching
	startupDone, cancel := p.startupDone, p.Cancel
	if p.publishingCancel != nil {
		p.publishingCancel()
		p.publishingCancel = nil
	}
	if p.startupCancel != nil {
		p.startupCancel()
	}
	registry.mu.Unlock()
	// Let in-flight spawns attach or clean themselves up before draining. This
	// cancellation affects startup waits, not the already-serving processes.
	if startupDone != nil {
		<-startupDone
	}
	ownsAdmission := admission == nil
	if ownsAdmission {
		admission, ownsAdmission = acquireStopAdmission(projectID, stop.admissionReady)
	}
	if ownsAdmission {
		defer admission.Release()
	}
	registry.mu.RLock()
	current := registry.projects[projectID]
	stillCurrent := current != nil && current.RunID == runID
	registry.mu.RUnlock()
	if !stillCurrent {
		return nil
	}
	cancelProjectBuilds(projectID, 10*time.Second)
	tunnel.StopTunnelForProject(projectID)
	stopErr := stopManagedRuntime(projectID, runID)
	for _, service := range p.Config.Services {
		if service.PreviewKind == PreviewKindStatic {
			closeStaticArtifactRuntime(projectID, service.ServiceID)
		}
	}
	if cancel != nil {
		cancel()
	}
	process.StopHealthProbeForProject(projectID)
	process.StopMonitorForProject(projectID)
	process.StopLogPipeForProject(projectID)
	registry.mu.Lock()
	if p = registry.projects[projectID]; p != nil && p.RunID == runID {
		p.Status, p.ProcessStatus, p.HealthStatus = StatusStopped, "stopped", "unknown"
		if stopErr != nil {
			p.Status, p.ProcessStatus, p.HealthStatus = StatusError, "failed", "unhealthy"
		}
		p.TunnelStatus, p.TunnelURL = "DISCONNECTED", ""
		p.PublishingStatus = string(p.Config.Publishing.Mode)
		p.Running, p.StartedAt, p.stopDone = nil, nil, nil
		p.RamMB, p.CpuPercent = 0, 0
		p.RamAvailable, p.CpuAvailable = false, false
		p.Revision++
	}
	stop.err = stopErr
	close(stop.done)
	registry.mu.Unlock()
	return stopErr
}

// StartService starts exactly one configured service in an existing application
// run. A paired frontend requires its backend to have passed health checks.
func StartService(projectID, serviceID string, cb ApplicationCallbacks) error {
	return startService(projectID, serviceID, 0, cb, nil)
}

func startService(projectID, serviceID string, expectedRevision int64, cb ApplicationCallbacks, operationContext context.Context) error {
	token, err := AcquireProjectAdmission(projectID, "service start")
	if err != nil {
		return err
	}
	defer token.Release()
	if err := checkHostAllocation("", nil, cb.ConfirmHostWarning); err != nil {
		return err
	}
	return startServiceAdmitted(projectID, serviceID, expectedRevision, cb, operationContext, nil)
}

func startServiceAdmitted(projectID, serviceID string, expectedRevision int64, cb ApplicationCallbacks, operationContext context.Context, replacement *ServiceConfig) error {
	cb = normalizeApplicationCallbacks(cb)
	if operationContext != nil && operationContext.Err() != nil {
		return operationContext.Err()
	}
	registry.mu.Lock()
	p := registry.projects[projectID]
	if p == nil {
		registry.mu.Unlock()
		return fmt.Errorf("project %s not found", projectID)
	}
	var selected *ServiceConfig
	config := cloneProjectConfig(p.Config)
	for i := range config.Services {
		if config.Services[i].ServiceID == serviceID {
			selected = &config.Services[i]
		}
	}
	if selected == nil {
		registry.mu.Unlock()
		return fmt.Errorf("unknown service %q", serviceID)
	}
	if replacement != nil {
		*selected = *replacement
	}
	if expectedRevision != 0 && p.ConfigRevision != expectedRevision {
		registry.mu.Unlock()
		return fmt.Errorf("settings changed elsewhere; reload before starting")
	}
	if p.Ctx == nil || p.Ctx.Err() != nil || p.serviceRuns == nil || p.ProcessStatus == "stopped" {
		registry.mu.Unlock()
		return fmt.Errorf("start the application before starting an individual service")
	}
	if p.startupDone != nil || p.stopDone != nil {
		registry.mu.Unlock()
		return fmt.Errorf("application lifecycle operation is in progress")
	}
	backend, frontend, _, err := applicationServices(config)
	if err != nil {
		registry.mu.Unlock()
		return err
	}
	if selected.Role == ServiceRoleFrontend && backend != nil {
		run := p.serviceRuns[backend.ServiceID]
		if run == nil || run.status != "running" || run.health != "healthy" {
			registry.mu.Unlock()
			return fmt.Errorf("start the backend and wait until it is healthy before starting the frontend")
		}
	}
	if err = checkApplicationPortsLocked(projectID, []ServiceConfig{*selected}); err != nil {
		registry.mu.Unlock()
		return err
	}
	endpoint := ServiceEndpointResolution{}
	if selected.Role == ServiceRoleFrontend {
		decision, resolveErr := resolveProjectEndpoints(p)
		if resolveErr == nil {
			endpoint, resolveErr = decision.ServiceBindings(config, false)
		}
		if resolveErr != nil {
			registry.mu.Unlock()
			return resolveErr
		}
	}
	if selected.PreviewKind == PreviewKindStatic {
		registry.mu.Unlock()
		return fmt.Errorf("start static service %s from its verified preview", serviceID)
	}
	if selected.PreviewKind == PreviewKindCommand {
		if err := checkConfiguredBuild(p, *selected); err != nil {
			registry.mu.Unlock()
			return err
		}
	}
	runID, runCtx := p.RunID, p.Ctx
	startupParent := runCtx
	if operationContext != nil {
		startupParent = operationContext
	}
	startupCtx, cancel := context.WithCancel(startupParent)
	done := make(chan struct{})
	p.startupDone, p.startupCancel = done, cancel
	registry.mu.Unlock()
	defer finishApplicationStartup(projectID, runID, done, cancel)
	err = startAndCheckService(projectID, *selected, configuredServicePurpose(*selected), runID, runCtx, startupCtx, endpoint, cb)
	if err != nil {
		markApplicationFailed(projectID, runID, err.Error())
		return err
	}
	registry.mu.RLock()
	current := registry.projects[projectID]
	needGateway := current != nil && current.RunID == runID && current.gateway == nil && backend != nil && (frontend != nil || config.BackendEndpoint != nil && config.BackendEndpoint.GatewayMode == GatewayModeGateway)
	registry.mu.RUnlock()
	if needGateway {
		g, gatewayErr := startGatewayForApplication(projectID, runID, backend, frontend, config.BackendEndpoint)
		if gatewayErr != nil {
			return gatewayErr
		}
		if err = setManagedGateway(projectID, runID, g); err != nil {
			_ = g.Stop(context.Background())
			return err
		}
	}
	registry.mu.Lock()
	if p = registry.projects[projectID]; p != nil && p.RunID == runID {
		refreshApplicationStateLocked(p)
		if p.gateway != nil && publishThroughGateway(config, frontend != nil) {
			p.publishPort = p.gatewayPort
		}
	}
	registry.mu.Unlock()
	return nil
}

func StopService(projectID, serviceID string) error {
	token, err := AcquireProjectAdmission(projectID, "service stop")
	if err != nil {
		return err
	}
	defer token.Release()
	return stopServiceAdmitted(projectID, serviceID)
}

func stopServiceAdmitted(projectID, serviceID string) error {
	registry.mu.Lock()
	p := registry.projects[projectID]
	if p == nil {
		registry.mu.Unlock()
		return fmt.Errorf("project %s not found", projectID)
	}
	if p.startupDone != nil || p.stopDone != nil {
		registry.mu.Unlock()
		return fmt.Errorf("application lifecycle operation is in progress; stop the application to cancel startup")
	}
	run := p.serviceRuns[serviceID]
	if run == nil {
		registry.mu.Unlock()
		return fmt.Errorf("service %s has no active run", serviceID)
	}
	if run.stopping {
		registry.mu.Unlock()
		return fmt.Errorf("service %s is stopping", serviceID)
	}
	if run.status == "stopped" {
		registry.mu.Unlock()
		return nil
	}
	if run.runtimeMode == "static" {
		registry.mu.Unlock()
		return stopStaticPreview(projectID, serviceID)
	}
	run.stopping = true
	if run.config.Role == ServiceRoleBackend {
		invalidateBackendPublicHealthLocked(p)
	}
	directPublished := p.publishPort == run.config.Port
	if directPublished {
		if p.publishingCancel != nil {
			p.publishingCancel()
			p.publishingCancel = nil
		}
		revokePublicationEndpointLocked(p)
		p.TunnelStatus, p.PublishingStatus = "DISCONNECTED", "disconnected"
	}
	runID := p.RunID
	// Reserve the application operation so concurrent whole-app stop/restart
	// cannot replace workers while this service is being stopped.
	done := make(chan struct{})
	p.startupDone = done
	registry.mu.Unlock()
	defer finishApplicationStartup(projectID, runID, done, func() {})
	if directPublished {
		tunnel.StopTunnelForProject(projectID)
	}
	return stopManagedService(projectID, runID, run)
}
