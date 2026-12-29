package projects

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"localcloud/engine/core"
	"localcloud/engine/gateway"
	"localcloud/engine/keyring"
	"localcloud/engine/process"
	"localcloud/engine/scanner"
	"localcloud/engine/tunnel"
)

type ProjectStatus string

const (
	StatusStopped   ProjectStatus = "stopped"
	StatusLaunching ProjectStatus = "launching"
	StatusRunning   ProjectStatus = "running"
	StatusError     ProjectStatus = "error"
)

type Project struct {
	ProjectID             string
	RunID                 string
	Revision              int64
	ConfigRevision        int64
	EndpointGeneration    int64
	PublicationGeneration int64
	PublicHealth          PublicBackendHealth
	endpointSnapshot      *endpointRuntime
	Deployment            *FrontendDeployment
	ScanResult            *scanner.ScanResult
	Config                ProjectConfig
	Builds                map[string]ServiceBuildRecord
	RunConfig             process.RunConfig
	Running               *process.RunningProcess
	TunnelStatus          string
	TunnelURL             string
	Status                ProjectStatus
	ProcessStatus         string
	HealthStatus          string
	PublishingStatus      string
	LimitsStatus          string
	FrontendStatus        string
	RamMB                 int64
	RamAvailable          bool
	CpuPercent            float64
	CpuAvailable          bool
	LastOOMAt             *time.Time
	Ctx                   context.Context
	Cancel                context.CancelFunc
	CreatedAt             time.Time
	StartedAt             *time.Time
	NeedsAttention        bool
	AttentionReason       string

	// runtime-only multi-service state. These fields are intentionally omitted
	// from persisted JSON; a restart always restores services stopped.
	serviceRuns        map[string]*managedService
	gateway            *gateway.Gateway
	gatewayURL         string
	gatewayPort        int
	publishPort        int
	BackendEndpointURL string
	startupDone        chan struct{}
	startupCancel      context.CancelFunc
	publishingCancel   context.CancelFunc
	stopDone           *applicationStop
}

// ServiceBuildRecord is persisted deployment identity. It intentionally omits
// artifact roots, file manifests, handles, listeners, and executable paths.
type ServiceBuildRecord struct {
	ArtifactID         string    `json:"artifactID,omitempty"`
	ProjectID          string    `json:"projectID"`
	ServiceID          string    `json:"serviceID"`
	BuildOperationID   string    `json:"buildOperationID"`
	ConfigRevision     int64     `json:"configRevision"`
	EndpointSnapshot   string    `json:"endpointSnapshot"`
	EndpointGeneration int64     `json:"endpointGeneration"`
	Purpose            string    `json:"purpose"`
	CreatedAt          time.Time `json:"createdAt"`
}

// primaryServiceID returns the stable service key used by the compatibility
// single-service lifecycle. Projects created before schema v2 do not have a
// Services collection, so their derived key is deterministic and still keeps
// telemetry isolated from other projects. Once multiple services are wired,
// each configured service uses its own ServiceID directly.
func primaryServiceID(p *Project) string {
	if p != nil {
		for _, role := range []ServiceRole{ServiceRoleWeb, ServiceRoleFrontend, ServiceRoleBackend} {
			for _, svc := range p.Config.Services {
				if svc.Role == role && svc.ServiceID != "" {
					return svc.ServiceID
				}
			}
		}
		if len(p.Config.Services) > 0 && p.Config.Services[0].ServiceID != "" {
			return p.Config.Services[0].ServiceID
		}
		if p.ProjectID != "" {
			return p.ProjectID + "-web"
		}
	}
	return "web"
}

type ProjectState struct {
	ProjectID             string              `json:"projectID"`
	RunID                 string              `json:"runID,omitempty"`
	Revision              int64               `json:"revision"`
	ConfigRevision        int64               `json:"configRevision"`
	EndpointGeneration    int64               `json:"endpointGeneration"`
	PublicationGeneration int64               `json:"publicationGeneration"`
	PublicHealth          PublicBackendHealth `json:"publicHealth"`
	Deployment            *FrontendDeployment `json:"deployment,omitempty"`
	Name                  string              `json:"name"`
	Version               string              `json:"version"`
	Framework             string              `json:"framework"`
	Port                  int                 `json:"port"`
	TunnelURL             string              `json:"tunnelURL"`
	TunnelStatus          string              `json:"tunnelStatus"`
	Status                string              `json:"status"` // legacy compatibility
	ProcessStatus         string              `json:"processStatus"`
	HealthStatus          string              `json:"healthStatus"`
	PublishingStatus      string              `json:"publishingStatus"`
	LimitsStatus          string              `json:"limitsStatus"`
	FrontendStatus        string              `json:"frontendStatus"`
	RamMB                 int64               `json:"ramMB"`
	RamAvailable          bool                `json:"ramAvailable"`
	CpuPercent            float64             `json:"cpuPercent"`
	CpuAvailable          bool                `json:"cpuAvailable"`
	MemoryLimitMB         int64               `json:"memoryLimitMB"`
	CPUCores              float64             `json:"cpuCores"`
	Runtime               string              `json:"runtime"`
	ScriptName            string              `json:"scriptName"`
	ProjectPath           string              `json:"projectPath"`
	DevCommand            string              `json:"devCommand"`
	HasNode               bool                `json:"hasNode"`
	HasBun                bool                `json:"hasBun"`
	NeedsAttention        bool                `json:"needsAttention,omitempty"`
	AttentionReason       string              `json:"attentionReason,omitempty"`
	CreatedAt             time.Time           `json:"createdAt"`
	Config                ProjectConfig       `json:"config"`
	Services              []ServiceState      `json:"services,omitempty"`
	GatewayURL            string              `json:"gatewayURL,omitempty"`
	GatewayStatus         string              `json:"gatewayStatus,omitempty"`
	BackendEndpointURL    string              `json:"backendEndpointURL,omitempty"`
}

type ProjectRegistry struct {
	mu         sync.RWMutex
	persistMu  sync.Mutex // serializes filesystem writes; never held while mu is held
	projects   map[string]*Project
	storageDir string
	revision   int64
	loadErr    error
}

var (
	rootCtxMu sync.RWMutex
	rootCtx   context.Context = context.Background()
)

// SetRootContext sets the parent context for all project runs (e.g. from App startup).
func SetRootContext(ctx context.Context) {
	rootCtxMu.Lock()
	defer rootCtxMu.Unlock()
	rootCtx = ctx
}

func getRootContext() context.Context {
	rootCtxMu.RLock()
	defer rootCtxMu.RUnlock()
	if rootCtx == nil {
		return context.Background()
	}
	return rootCtx
}

func NewRegistry(storageDir string) *ProjectRegistry {
	return &ProjectRegistry{
		projects:   make(map[string]*Project),
		storageDir: storageDir,
	}
}

var registry = NewRegistry("")

// pendingRemovalMu serializes journal read-modify-write operations across project IDs.
var pendingRemovalMu sync.Mutex

// SetStorageDir sets the storage directory used by the global registry.
func SetStorageDir(dir string) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.storageDir = dir
}

// ResetForTesting resets the registry with a clean map and an injected storage directory.
func ResetForTesting(dir string) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.projects = make(map[string]*Project)
	registry.storageDir = dir
	registry.revision = 0
	registry.loadErr = nil
	resetProjectAdmissions()
	resetBuildStateForTesting()
}

func RegisterProject(scan *scanner.ScanResult, cfg process.RunConfig) (string, error) {
	pConfig := ProjectConfig{
		Run:        cfg,
		Health:     DefaultHealthConfig(),
		Publishing: DefaultPublishingConfig(),
	}
	return RegisterProjectWithConfig(scan, pConfig)
}

func RegisterProjectWithConfig(scan *scanner.ScanResult, cfg ProjectConfig) (string, error) {
	cfg.DockerLinks = nil // New links require a live daemon identity check.
	registry.persistMu.Lock()
	defer registry.persistMu.Unlock()
	if err := getRootContext().Err(); err != nil {
		return "", err
	}
	if scan == nil {
		return "", fmt.Errorf("scan result cannot be nil")
	}
	cfg = cloneProjectConfig(cfg)
	if cfg.Run.Framework == "" {
		cfg.Run.Framework = scan.Framework
	}
	if err := cfg.NormalizeAndValidate(); err != nil {
		return "", fmt.Errorf("invalid project configuration: %w", err)
	}
	if err := checkHostAllocation("", &cfg, nil); err != nil {
		return "", err
	}

	registry.mu.Lock()

	id := uuid.New().String()
	ctx, cancel := context.WithCancel(context.Background())

	p := &Project{
		ProjectID:        id,
		Revision:         1,
		ConfigRevision:   1,
		ScanResult:       scan,
		Config:           cfg,
		Builds:           make(map[string]ServiceBuildRecord),
		RunConfig:        cfg.Run,
		Status:           StatusStopped,
		ProcessStatus:    "stopped",
		HealthStatus:     "unknown",
		PublishingStatus: string(cfg.Publishing.Mode),
		LimitsStatus:     "pending",
		FrontendStatus:   "unlinked",
		Ctx:              ctx,
		Cancel:           cancel,
		CreatedAt:        time.Now(),
	}
	if cfg.Frontend != nil {
		p.FrontendStatus = "idle"
	}

	registry.mu.Unlock()

	if err := registry.persistCandidate(id, p); err != nil {
		cancel()
		return "", err
	}
	registry.mu.Lock()
	registry.projects[id] = p
	registry.mu.Unlock()

	return id, nil
}

func UnregisterProject(projectID string) error {
	registry.persistMu.Lock()
	defer registry.persistMu.Unlock()
	registry.mu.RLock()
	p, ok := registry.projects[projectID]
	registry.mu.RUnlock()
	if !ok {
		return fmt.Errorf("project %s not found", projectID)
	}
	if p.Status == StatusLaunching || p.Status == StatusRunning || p.ProcessStatus == "starting" || p.ProcessStatus == "running" || p.ProcessStatus == "partial" || p.ProcessStatus == "stopping" {
		return fmt.Errorf("project %s is still active", projectID)
	}
	if p.Deployment != nil && (p.Deployment.Status == "creating" || p.Deployment.Status == "creating_project" || p.Deployment.Status == "unknown") {
		if err := recordDeploymentTombstone(projectID, *p.Deployment); err != nil {
			return fmt.Errorf("preserve unresolved deployment before project removal: %w", err)
		}
	}
	if err := registry.persistCandidate(projectID, nil); err != nil {
		return err
	}
	registry.mu.Lock()
	delete(registry.projects, projectID)
	registry.mu.Unlock()
	if p.Cancel != nil {
		p.Cancel()
	}
	return nil
}

func GetProject(projectID string) (*Project, error) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()

	project, ok := registry.projects[projectID]
	if !ok {
		return nil, fmt.Errorf("project %s not found", projectID)
	}
	return project, nil
}

func ListProjects() []ProjectState {
	registry.mu.RLock()
	defer registry.mu.RUnlock()

	result := make([]ProjectState, 0, len(registry.projects))
	for _, p := range registry.projects {
		config := cloneProjectConfig(p.Config)
		procStatus := p.ProcessStatus
		if procStatus == "" {
			procStatus = string(p.Status)
		}
		hlthStatus := p.HealthStatus
		if hlthStatus == "" {
			hlthStatus = "unknown"
		}
		pubStatus := p.PublishingStatus
		if pubStatus == "" {
			pubStatus = string(p.Config.Publishing.Mode)
		}
		limStatus := p.LimitsStatus
		if limStatus == "" {
			limStatus = "pending"
		}
		frontStatus := p.FrontendStatus
		if frontStatus == "" {
			if p.Config.Frontend != nil {
				frontStatus = "idle"
			} else {
				frontStatus = "unlinked"
			}
		}

		state := ProjectState{
			ProjectID:             p.ProjectID,
			RunID:                 p.RunID,
			Revision:              p.Revision,
			ConfigRevision:        p.ConfigRevision,
			Deployment:            cloneDeployment(p.Deployment),
			Name:                  p.ScanResult.Name,
			Version:               p.ScanResult.Version,
			Framework:             p.ScanResult.Framework,
			Port:                  p.RunConfig.Port,
			TunnelURL:             p.TunnelURL,
			TunnelStatus:          p.TunnelStatus,
			Status:                string(p.Status),
			ProcessStatus:         procStatus,
			HealthStatus:          hlthStatus,
			PublishingStatus:      pubStatus,
			LimitsStatus:          limStatus,
			FrontendStatus:        frontStatus,
			RamMB:                 p.RamMB,
			RamAvailable:          p.RamAvailable,
			CpuPercent:            p.CpuPercent,
			CpuAvailable:          p.CpuAvailable,
			MemoryLimitMB:         p.RunConfig.MemoryMB,
			CPUCores:              p.RunConfig.CPUCores,
			Runtime:               p.RunConfig.Runtime,
			ScriptName:            p.RunConfig.ScriptName,
			ProjectPath:           p.ScanResult.ProjectPath,
			DevCommand:            p.ScanResult.DevCommand,
			HasNode:               p.ScanResult.HasNode,
			HasBun:                p.ScanResult.HasBun,
			NeedsAttention:        p.NeedsAttention,
			AttentionReason:       p.AttentionReason,
			CreatedAt:             p.CreatedAt,
			Config:                config,
			GatewayURL:            p.gatewayURL,
			GatewayStatus:         gatewayStatus(p),
			BackendEndpointURL:    p.BackendEndpointURL,
			EndpointGeneration:    p.EndpointGeneration,
			PublicationGeneration: p.PublicationGeneration,
			PublicHealth:          p.PublicHealth,
		}
		state.Services = serviceStatesLocked(p)
		result = append(result, state)
	}

	// Deterministic sorting: CreatedAt, then Name, then ProjectID
	sort.Slice(result, func(i, j int) bool {
		if !result[i].CreatedAt.Equal(result[j].CreatedAt) {
			return result[i].CreatedAt.Before(result[j].CreatedAt)
		}
		if result[i].Name != result[j].Name {
			return result[i].Name < result[j].Name
		}
		return result[i].ProjectID < result[j].ProjectID
	})

	return result
}

func UpdateProjectStats(projectID string, ramMB int64, cpuPercent float64) {
	registry.mu.Lock()
	defer registry.mu.Unlock()

	project, ok := registry.projects[projectID]
	if !ok {
		return
	}
	project.RamMB = ramMB
	project.RamAvailable = true
	project.CpuPercent = cpuPercent
	project.CpuAvailable = true
}

// updateProjectStatsForRun applies monitor samples only while their run remains active.
func IsProjectRunCurrent(projectID, runID string) bool {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	p, ok := registry.projects[projectID]
	return ok && p.RunID == runID
}

func updateProjectStatsForRun(projectID, runID string, ctx context.Context, ramMB int64, cpuPercent float64, cpuAvailable bool) bool {
	registry.mu.Lock()
	defer registry.mu.Unlock()

	project := registry.projects[projectID]
	if project == nil || project.RunID != runID || ctx.Err() != nil {
		return false
	}
	project.RamMB, project.RamAvailable = ramMB, true
	project.CpuPercent, project.CpuAvailable = cpuPercent, cpuAvailable
	return true
}

func UpdateProjectTunnel(projectID, status, url string) {
	UpdateProjectTunnelWithRunID(projectID, "", status, url)
}

func UpdateProjectTunnelWithRunID(projectID, runID, status, url string) {
	updateProjectTunnelForPublication(projectID, runID, -1, status, url)
}

// Generation -1 is reserved for the legacy update wrappers. Connector callbacks
// always pass their captured generation so the check and endpoint update happen
// under the same lock, including when the application run has not changed.
func updateProjectTunnelForPublication(projectID, runID string, generation int64, status, url string) bool {
	registry.mu.Lock()
	defer registry.mu.Unlock()

	project, ok := registry.projects[projectID]
	if !ok {
		return false
	}
	if runID != "" && project.RunID != runID {
		return false
	}
	if generation >= 0 && (project.PublicationGeneration != generation || project.ProcessStatus == "stopped" || project.ProcessStatus == "stopping" || generation > 0 && project.publishingCancel == nil) {
		return false
	}
	if status == "RECONNECTING" {
		if project.gateway != nil {
			project.gateway.SuspendPublicURL(project.PublicationGeneration)
		}
		if project.TunnelURL != "" || project.PublicHealth.Status == "healthy" {
			project.EndpointGeneration++
		}
		project.TunnelURL, project.BackendEndpointURL = "", ""
		project.PublicHealth = PublicBackendHealth{Status: "unknown"}
	}
	if publicURL := url; publicURL != "" && status != "RECONNECTING" {
		if err := setPublicationEndpointLocked(project, publicURL); err != nil {
			status = "FAILED"
		}
	}
	if status == "FAILED" || status == "DISCONNECTED" {
		revokePublicationEndpointLocked(project)
	}
	if status != "CONNECTED" && project.PublicHealth.Status == "healthy" {
		project.PublicHealth = PublicBackendHealth{Status: "unknown"}
		project.EndpointGeneration++
	}
	project.TunnelStatus = status

	switch status {
	case "CONNECTED":
		project.PublishingStatus = "connected"
	case "CONNECTING":
		project.PublishingStatus = "connecting"
	case "RECONNECTING":
		project.PublishingStatus = "reconnecting"
	case "FAILED":
		project.PublishingStatus = "failed"
	case "DISCONNECTED":
		project.PublishingStatus = "stopped"
	}
	project.BackendEndpointURL = PublicBackendURL(project)
	project.Revision++
	return true
}

func MarkProjectOOM(projectID string) {
	MarkProjectOOMWithRunID(projectID, "")
}

func MarkProjectOOMWithRunID(projectID, runID string) {
	registry.mu.Lock()
	defer registry.mu.Unlock()

	project, ok := registry.projects[projectID]
	if !ok {
		return
	}
	if runID != "" && project.RunID != runID {
		return
	}
	project.Status = StatusError
	project.ProcessStatus = "failed"
	now := time.Now()
	project.LastOOMAt = &now
}

// applyProcessExit transitions a project after its dev server process ends.
// A clean exit (code 0) returns the project to stopped; any other code is an
// error. The dead process handle is dropped so it can never be stopped twice.
func applyProcessExit(projectID string, exitCode int) {
	applyProcessExitWithRunID(projectID, "", exitCode)
}

func applyProcessExitWithRunID(projectID string, runID string, exitCode int) {
	registry.mu.Lock()
	defer registry.mu.Unlock()

	project, ok := registry.projects[projectID]
	if !ok {
		return
	}
	if runID != "" && project.RunID != runID {
		return // ignore stale run callback
	}
	if exitCode == 0 {
		project.Status = StatusStopped
		project.ProcessStatus = "exited"
	} else {
		project.Status = StatusError
		project.ProcessStatus = "failed"
	}
	project.HealthStatus = "unhealthy"
	project.Running = nil
	project.TunnelStatus = "DISCONNECTED"
	project.TunnelURL = ""
	project.StartedAt = nil
}

func SetProjectRunning(projectID string, rp *process.RunningProcess) {
	SetProjectRunningWithRunID(projectID, "", rp)
}

func SetProjectRunningWithRunID(projectID, runID string, rp *process.RunningProcess) {
	registry.mu.Lock()
	defer registry.mu.Unlock()

	project, ok := registry.projects[projectID]
	if !ok {
		return
	}
	if runID != "" && project.RunID != runID {
		return
	}
	project.Running = rp
	project.Status = StatusRunning
	project.ProcessStatus = "running"
	now := time.Now()
	project.StartedAt = &now
}

func adaptResourceCallback(onResource func(projectID string, ramMB int64, cpuPercent float64, timestamp int64)) func(projectID, runID string, ramMB int64, cpuPercent float64, timestamp int64, cpuAvailable bool) {
	if onResource == nil {
		return nil
	}
	return func(id, _ string, ram int64, cpu float64, timestamp int64, _ bool) {
		onResource(id, ram, cpu, timestamp)
	}
}

func StartProject(projectID string, onLog func(projectID string, lines []string), onResource func(projectID string, ramMB int64, cpuPercent float64, timestamp int64), onOOM func(projectID string, memoryLimit int64), onTunnelStatus func(projectID, status, url string, err error), onLifecycle func(projectID, event string, data map[string]interface{}), confirmation ...func(string) bool) error {
	return startProjectWithResource(projectID, onLog, adaptResourceCallback(onResource), onOOM, onTunnelStatus, onLifecycle, confirmation...)
}

func StartProjectWithResourceIdentity(projectID string, onLog func(projectID string, lines []string), onResource func(projectID, runID string, ramMB int64, cpuPercent float64, timestamp int64, cpuAvailable bool), onOOM func(projectID string, memoryLimit int64), onTunnelStatus func(projectID, status, url string, err error), onLifecycle func(projectID, event string, data map[string]interface{}), confirmation ...func(string) bool) error {
	return startProjectWithResource(projectID, onLog, onResource, onOOM, onTunnelStatus, onLifecycle, confirmation...)
}

func startProjectWithResource(projectID string, onLog func(projectID string, lines []string), onResource func(projectID, runID string, ramMB int64, cpuPercent float64, timestamp int64, cpuAvailable bool), onOOM func(projectID string, memoryLimit int64), onTunnelStatus func(projectID, status, url string, err error), onLifecycle func(projectID, event string, data map[string]interface{}), confirmation ...func(string) bool) error {
	var confirm func(string) bool
	if len(confirmation) != 0 {
		confirm = confirmation[0]
	}
	if err := checkHostAllocation("", nil, confirm); err != nil {
		return err
	}
	if onLog == nil {
		onLog = func(string, []string) {}
	}
	if onResource == nil {
		onResource = func(string, string, int64, float64, int64, bool) {}
	}
	if onOOM == nil {
		onOOM = func(string, int64) {}
	}
	if onTunnelStatus == nil {
		onTunnelStatus = func(string, string, string, error) {}
	}
	if onLifecycle == nil {
		onLifecycle = func(string, string, map[string]interface{}) {}
	}
	registry.persistMu.Lock()
	defer registry.persistMu.Unlock()
	registry.mu.Lock()
	project, ok := registry.projects[projectID]
	if !ok {
		registry.mu.Unlock()
		return fmt.Errorf("project %s not found", projectID)
	}

	if project.ProcessStatus == "starting" || project.ProcessStatus == "running" || project.ProcessStatus == "stopping" {
		registry.mu.Unlock()
		return fmt.Errorf("project %s is already %s", projectID, project.ProcessStatus)
	}

	root := getRootContext()
	if err := root.Err(); err != nil {
		registry.mu.Unlock()
		return err
	}
	// Always renew context for clean restart lifecycle
	if project.Cancel != nil {
		project.Cancel()
	}
	runCtx, cancel := context.WithCancel(root)
	runID := fmt.Sprintf("run_%s", uuid.New().String()[:8])
	project.RunID = runID
	project.Ctx = runCtx
	project.Cancel = cancel
	project.Status = StatusLaunching
	project.ProcessStatus = "starting"
	project.HealthStatus = "checking"
	project.PublishingStatus = "off"
	if project.Config.Publishing.Mode != PublishingModeOff {
		project.PublishingStatus = "disconnected"
	}
	project.LimitsStatus = "pending"
	project.RamMB, project.CpuPercent = 0, 0
	project.RamAvailable, project.CpuAvailable = false, false
	project.Revision++

	runCfg := project.RunConfig
	serviceID := primaryServiceID(project)
	snapshot := cloneProject(project)
	project = &snapshot
	registry.mu.Unlock()
	finishCanceledStart := func() bool {
		if runCtx.Err() == nil {
			return false
		}
		registry.mu.Lock()
		if p, ok := registry.projects[projectID]; ok && p.RunID == runID {
			p.Status = StatusStopped
			p.ProcessStatus = "stopped"
			p.HealthStatus = "unknown"
			p.PublishingStatus = string(p.Config.Publishing.Mode)
			p.TunnelStatus = "DISCONNECTED"
			p.TunnelURL = ""
			p.Running = nil
			p.StartedAt = nil
		}
		registry.mu.Unlock()
		return true
	}

	// The scan supplied by the WebView and the persisted scan can be stale if
	// package.json changed after registration. Re-scan immediately before
	// execution and require the selected script to still exist. This keeps the
	// launch recipe backend-authoritative without executing arbitrary input.
	latestScan, scanErr := scanner.ScanProject(runCfg.ProjectPath)
	if scanErr != nil {
		if finishCanceledStart() {
			return nil
		}
		cancel()
		registry.mu.Lock()
		if p, ok := registry.projects[projectID]; ok && p.RunID == runID {
			p.Status = StatusError
			p.ProcessStatus = "failed"
			p.HealthStatus = "unhealthy"
		}
		registry.mu.Unlock()
		return fmt.Errorf("project validation failed before start: %w", scanErr)
	}
	if _, ok := latestScan.Scripts[runCfg.ScriptName]; !ok {
		if finishCanceledStart() {
			return nil
		}
		cancel()
		registry.mu.Lock()
		if p, ok := registry.projects[projectID]; ok && p.RunID == runID {
			p.Status = StatusError
			p.ProcessStatus = "failed"
			p.HealthStatus = "unhealthy"
		}
		registry.mu.Unlock()
		return fmt.Errorf("script %q is no longer present in package.json", runCfg.ScriptName)
	}

	if err := dockerRunner(dockerCommand).startDockerLinks(runCtx, projectID, project.Config.DockerLinks); err != nil {
		if finishCanceledStart() {
			return nil
		}
		cancel()
		registry.mu.Lock()
		if p, ok := registry.projects[projectID]; ok && p.RunID == runID {
			p.Status = StatusError
			p.ProcessStatus = "failed"
			p.HealthStatus = "unhealthy"
		}
		registry.mu.Unlock()
		return err
	}

	rp, err := process.RunDevServer(runCtx, runCfg, func(event string, data interface{}) {
		// RunID ownership check on event callbacks
		registry.mu.RLock()
		p, exists := registry.projects[projectID]
		isCur := exists && p.RunID == runID
		registry.mu.RUnlock()
		if !isCur {
			return // Ignore events from obsolete run
		}

		switch event {
		case "process-log":
			if logLines, ok := data.([]string); ok {
				onLog(projectID, logLines)
			}
		case "process-oom":
			if d, ok := data.(map[string]interface{}); ok {
				if limit, ok := d["memoryLimit"].(int64); ok {
					MarkProjectOOMWithRunID(projectID, runID)
					onOOM(projectID, limit)
				}
			}
			applyProcessExitWithRunID(projectID, runID, 137)
			registry.mu.Lock()
			if p, ok := registry.projects[projectID]; ok && p.RunID == runID && p.Cancel != nil {
				p.Cancel()
			}
			registry.mu.Unlock()
		case "process-exit":
			code := 0
			if d, ok := data.(map[string]interface{}); ok {
				if c, ok := d["code"].(int); ok {
					code = c
				}
			}
			applyProcessExitWithRunID(projectID, runID, code)
			// Tear down this run's tunnel/monitor/log pipe, but only if no
			// restart has replaced the context in the meantime.
			registry.mu.Lock()
			if p, ok := registry.projects[projectID]; ok && p.RunID == runID && p.Cancel != nil {
				p.Cancel()
			}
			registry.mu.Unlock()
			if d, ok := data.(map[string]interface{}); ok {
				onLifecycle(projectID, event, d)
			}
		case "process-limits":
			if d, ok := data.(map[string]interface{}); ok {
				if st, ok := d["status"].(string); ok {
					registry.mu.Lock()
					if cur, ok := registry.projects[projectID]; ok && cur.RunID == runID {
						cur.LimitsStatus = st
					}
					registry.mu.Unlock()
				}
				onLifecycle(projectID, event, d)
			}
		case "process-started", "process-warn":
			if d, ok := data.(map[string]interface{}); ok {
				onLifecycle(projectID, event, d)
			}
		}
	})
	if err != nil {
		if finishCanceledStart() {
			return nil
		}
		registry.mu.Lock()
		if p, ok := registry.projects[projectID]; ok && p.RunID == runID {
			p.Status = StatusError
			p.ProcessStatus = "failed"
			p.HealthStatus = "unhealthy"
		}
		registry.mu.Unlock()
		return err
	}

	// Attach running process only if this run is still current
	registry.mu.Lock()
	current, exists := registry.projects[projectID]
	if !exists || current.RunID != runID || runCtx.Err() != nil {
		registry.mu.Unlock()
		process.StopDevServer(rp)
		return nil
	}
	current.Running = rp
	current.Status = StatusRunning
	current.ProcessStatus = "running"
	now := time.Now()
	current.StartedAt = &now
	registry.mu.Unlock()

	go process.StartLogPipeForService(projectID, serviceID, runID, runCtx, rp.LogChan, func(eventName string, data interface{}) {
		registry.mu.RLock()
		p, exists := registry.projects[projectID]
		isCur := exists && p.RunID == runID
		registry.mu.RUnlock()
		if !isCur {
			return
		}
		if d, ok := data.(map[string]interface{}); ok {
			if lines, ok := d["lines"].([]string); ok {
				onLog(projectID, lines)
			}
		}
	})

	go process.StartResourceMonitorForService(projectID, serviceID, runID, runCtx, rp.PID, runCfg.MemoryMB, int(runCfg.CPUCores*100), func(eventName string, data interface{}) {
		handleResourceMonitorEvent(projectID, runID, runCtx, data, onResource)
	})

	// Local health probe: checks the loopback port with configured HealthConfig
	probeInterval := 5 * time.Second
	probeCfg := process.HealthProbeConfig{
		Path:           project.Config.Health.Path,
		ExpectedStatus: project.Config.Health.ExpectedStatus,
		StartupSeconds: project.Config.Health.StartupSeconds,
		Interval:       probeInterval,
	}
	go process.StartHealthProbeForService(projectID, serviceID, runID, runCtx, runCfg.Port, probeCfg, func(alive bool) {
		registry.mu.Lock()
		if p, ok := registry.projects[projectID]; ok && p.RunID == runID {
			if alive {
				p.HealthStatus = "healthy"
			} else {
				p.HealthStatus = "unhealthy"
			}
		}
		registry.mu.Unlock()
		onLifecycle(projectID, "server-health", map[string]interface{}{"alive": alive})
	})
	return nil
}

func handleResourceMonitorEvent(projectID, runID string, runCtx context.Context, data interface{}, onResource func(projectID, runID string, ramMB int64, cpuPercent float64, timestamp int64, cpuAvailable bool)) {
	d, ok := data.(map[string]interface{})
	if !ok {
		return
	}
	ram, ramOK := d["ramMB"].(int64)
	cpu, cpuOK := d["cpuPercent"].(float64)
	timestamp, timeOK := d["timestamp"].(int64)
	if !ramOK || !cpuOK || !timeOK {
		return
	}
	cpuAvailable, _ := d["cpuAvailable"].(bool)
	if !updateProjectStatsForRun(projectID, runID, runCtx, ram, cpu, cpuAvailable) {
		return
	}
	onResource(projectID, runID, ram, cpu, timestamp, cpuAvailable)
}

func startPublishingWithIO(project *Project, localHealthyCh <-chan struct{}, onTunnelStatus func(string, string, string, error), network publicBackendProbeIO, client *tunnel.CloudflareClient) {
	if onTunnelStatus == nil {
		onTunnelStatus = func(string, string, string, error) {}
	}
	emit := onTunnelStatus
	onTunnelStatus = func(id, status, publicURL string, err error) {
		if project.Ctx.Err() != nil || !updateProjectTunnelForPublication(id, project.RunID, project.PublicationGeneration, status, publicURL) {
			return
		}
		emit(id, status, publicURL, err)
	}

	projectID := project.ProjectID
	runID := project.RunID
	runCtx := project.Ctx
	runCfg := project.RunConfig
	publishPort := runCfg.Port
	if project.publishPort > 0 {
		publishPort = project.publishPort
	}
	pubMode := project.Config.Publishing.Mode
	emitFailure := func(err error) {
		if err == nil {
			return
		}
		// Tunnel implementations report failures themselves when they have
		// already transitioned their state. Avoid a second toast/event while
		// still surfacing errors from preflight or persistence failures.
		current, snapshotErr := SnapshotProject(projectID)
		if snapshotErr != nil || current.PublishingStatus != "failed" {
			onTunnelStatus(projectID, "FAILED", "", err)
		}
	}
	// Publishing: only start tunnel if requested (NOT local-only / off)
	// Publishing must wait for local server to become healthy before proceeding!
	if pubMode == PublishingModeTemporary {
		go func() {
			startupTimeout := time.Duration(project.Config.Health.StartupSeconds) * time.Second
			if startupTimeout <= 0 {
				startupTimeout = 45 * time.Second
			}
			select {
			case <-runCtx.Done():
				return
			case <-time.After(startupTimeout):
				onTunnelStatus(projectID, "FAILED", "", fmt.Errorf("local server failed to become healthy within %v; publishing aborted", startupTimeout))
				return
			case <-localHealthyCh:
				// Local health confirmed, start publishing!
			}

			if err := tunnel.StartEphemeralTunnelWithGeneration(projectID, runID, project.PublicationGeneration, runCtx, publishPort, func(status, url string, err error) {
				onTunnelStatus(projectID, status, url, err)
				if status == "REGISTERED" && err == nil {
					promotePublicationAfterHealth(projectID, runID, project.PublicationGeneration, runCtx, onTunnelStatus, network)
				}
			}); err != nil {
				emitFailure(err)
			}
		}()
	} else if pubMode == PublishingModeNamed {
		go func() {
			startupTimeout := time.Duration(project.Config.Health.StartupSeconds) * time.Second
			if startupTimeout <= 0 {
				startupTimeout = 45 * time.Second
			}
			select {
			case <-runCtx.Done():
				return
			case <-time.After(startupTimeout):
				onTunnelStatus(projectID, "FAILED", "", fmt.Errorf("local server failed to become healthy within %v; publishing aborted", startupTimeout))
				return
			case <-localHealthyCh:
				// Local health confirmed, start publishing!
			}

			token := ""
			if project.Config.Publishing.ConnectionID != "" {
				if t, err := keyring.GetSecret("provider.cloudflare", project.Config.Publishing.ConnectionID); err == nil && t != "" {
					token = t
				} else if t, err := keyring.GetSecret("cloudflare", project.Config.Publishing.ConnectionID); err == nil && t != "" {
					token = t
				}
			}
			params := tunnel.NamedTunnelParams{
				ProjectID:   projectID,
				RunID:       runID,
				LocalPort:   publishPort,
				Domain:      project.Config.Publishing.Hostname,
				AccountID:   project.Config.Publishing.AccountID,
				APIToken:    token,
				TunnelID:    project.Config.Publishing.TunnelID,
				DNSRecordID: project.Config.Publishing.DNSRecordID,
				ZoneID:      project.Config.Publishing.ZoneID,
				HealthPath:  project.Config.Health.Path, ExpectedStatus: project.Config.Health.ExpectedStatus,
				Generation: project.PublicationGeneration,
				Checkpoint: func(prov tunnel.ProvisionedNamedTunnel) error {
					return changeProject(projectID, func(p *Project) error {
						if p.RunID != runID {
							return fmt.Errorf("run superseded")
						}
						p.Config.Publishing.TunnelID = prov.TunnelID
						p.Config.Publishing.ZoneID = prov.ZoneID
						p.Config.Publishing.DNSRecordID = prov.DNSRecordID
						p.Config.Publishing.OwnedTunnel = p.Config.Publishing.OwnedTunnel || prov.OwnedTunnel
						p.Config.Publishing.OwnedDNS = p.Config.Publishing.OwnedDNS || prov.OwnedDNS
						return nil
					})
				},
			}
			prov, err := tunnel.StartNamedTunnelForProjectWithClient(runCtx, params, client, func(status, url string, err error) {
				onTunnelStatus(projectID, status, url, err)
				if status == "REGISTERED" && err == nil {
					promotePublicationAfterHealth(projectID, runID, project.PublicationGeneration, runCtx, onTunnelStatus, network)
				}
			})
			if err != nil {
				emitFailure(err)
			} else if prov != nil {
				if err := changeProject(projectID, func(p *Project) error {
					if p.RunID != runID {
						return fmt.Errorf("run superseded")
					}
					p.Config.Publishing.TunnelID = prov.TunnelID
					p.Config.Publishing.ZoneID = prov.ZoneID
					p.Config.Publishing.DNSRecordID = prov.DNSRecordID
					return nil
				}); err != nil {
					onTunnelStatus(projectID, "FAILED", "", err)
				}

			}
		}()
	}

}

// promotePublicationAfterHealth completes the resolver-safe public readiness
// gate after a connector has registered. URL discovery and registration are
// useful intermediate state, but they never authorize a frontend that needs a
// public backend until the configured health path is reachable.
func promotePublicationAfterHealth(projectID, runID string, generation int64, ctx context.Context, emit func(string, string, string, error), network publicBackendProbeIO) {
	probe, err := tunnel.BeginPublicReadinessProbe(projectID, generation)
	if err != nil || ctx.Err() != nil {
		return
	}
	go func() {
		health, err := awaitPublicBackendHealth(probe.Context(), func(checkCtx context.Context) (PublicBackendHealth, error) {
			return checkPublicBackend(checkCtx, projectID, 0, network)
		})
		if err != nil {
			// The connector owner reports timeout/exit and decides whether to
			// retry. A failed probe must never cancel a replacement attempt.
			return
		}
		if !probe.Complete() {
			return
		}
		if updateProjectTunnelForPublication(projectID, runID, generation, "CONNECTED", health.URL) && emit != nil {
			emit(projectID, "CONNECTED", health.URL, nil)
		}
	}()
}

func stopProjectAdmitted(projectID string, admission *ProjectAdmissionToken) error {
	registry.mu.RLock()
	project := registry.projects[projectID]
	if project == nil {
		registry.mu.RUnlock()
		return fmt.Errorf("project %s not found", projectID)
	}
	runID := project.RunID
	applicationRun := project.serviceRuns != nil || project.startupDone != nil || project.gateway != nil
	registry.mu.RUnlock()
	if applicationRun {
		return stopApplicationRunAdmitted(projectID, runID, admission)
	}
	return StopProject(projectID)
}

func StopProject(projectID string) error {
	cancelProjectBuilds(projectID, 10*time.Second)
	registry.mu.Lock()
	project, ok := registry.projects[projectID]
	if !ok {
		registry.mu.Unlock()
		return fmt.Errorf("project %s not found", projectID)
	}
	if project.serviceRuns != nil || project.startupDone != nil || project.gateway != nil {
		runID := project.RunID
		registry.mu.Unlock()
		return stopApplicationRun(projectID, runID)
	}
	if project.ProcessStatus == "stopped" && project.Status == StatusStopped && project.Running == nil {
		registry.mu.Unlock()
		return nil // idempotent stop
	}

	project.ProcessStatus = "stopping"
	running := project.Running
	if running != nil {
		running.Stopping.Store(true)
	}
	cancel := project.Cancel
	runID := project.RunID
	registry.mu.Unlock()

	// Cancel context to signal all child workers (logpipe, monitor, probe, tunnel)
	if cancel != nil {
		cancel()
	}

	tunnel.StopTunnelForProject(projectID)
	stopManagedRuntime(projectID, runID)
	process.StopHealthProbeForProject(projectID)
	process.StopMonitorForProject(projectID)
	process.StopLogPipeForProject(projectID)

	if running != nil {
		process.StopDevServer(running)
	}

	registry.mu.Lock()
	if p, ok := registry.projects[projectID]; ok && p.RunID == runID {
		p.Status = StatusStopped
		p.ProcessStatus = "stopped"
		p.HealthStatus = "unknown"
		p.PublishingStatus = string(p.Config.Publishing.Mode)
		p.TunnelStatus = "DISCONNECTED"
		p.TunnelURL = ""
		p.Running = nil
		p.StartedAt = nil
	}
	registry.mu.Unlock()

	return nil
}

// ShutdownAllProjects requests cleanup for all projects concurrently. The
// caller's deadline bounds the wait, not the already-requested cleanup.
func ShutdownAllProjects(ctx context.Context) error {
	registry.mu.RLock()
	pending := make(map[string]struct{}, len(registry.projects))
	for id := range registry.projects {
		pending[id] = struct{}{}
	}
	registry.mu.RUnlock()

	type result struct {
		id  string
		err error
	}
	results := make(chan result, len(pending))
	for id := range pending {
		go func() { results <- result{id, StopProject(id)} }()
	}
	var stopErr error
	collect := func(r result) {
		delete(pending, r.id)
		if r.err != nil {
			stopErr = errors.Join(stopErr, fmt.Errorf("stop project %s: %w", r.id, r.err))
		}
	}
	for len(pending) != 0 {
		select {
		case r := <-results:
			collect(r)
		case <-ctx.Done():
			for len(pending) != 0 {
				select {
				case r := <-results:
					collect(r)
				default:
					ids := make([]string, 0, len(pending))
					for id := range pending {
						ids = append(ids, id)
					}
					sort.Strings(ids)
					return errors.Join(stopErr, fmt.Errorf("project cleanup unconfirmed for %v: %w", ids, ctx.Err()))
				}
			}
		}
	}
	return stopErr
}

func removeProjectRecoveryReference(projectID string) error {
	config, err := core.LoadConfig()
	if err != nil {
		return err
	}
	if config.Recovery == nil {
		return nil
	}
	projects := config.Recovery.Projects
	filtered := projects[:0]
	for _, member := range projects {
		if member.ProjectID != projectID {
			filtered = append(filtered, member)
		}
	}
	if len(filtered) == len(projects) {
		return nil
	}
	config.Recovery.Projects = filtered
	return core.SaveConfig(config)
}

func RemoveProject(projectID string) error {
	if projectID == "" || uuid.Validate(projectID) != nil {
		return fmt.Errorf("invalid project ID")
	}
	token, err := AcquireProjectAdmission(projectID, "project removal")
	if err != nil {
		return err
	}
	defer token.Release()
	registry.mu.RLock()
	_, exists := registry.projects[projectID]
	registry.mu.RUnlock()
	pending, err := pendingProjectRemovals()
	if err != nil {
		return err
	}
	if !exists && !containsProjectID(pending, projectID) {
		return fmt.Errorf("project %s not found", projectID)
	}
	if !exists {
		return finishPendingProjectRemoval(projectID)
	}
	// Read both external stores before stopping or unregistering the project.
	// Each cleanup reloads under its own write lock, preserving concurrent edits.
	if _, err := core.LoadConfig(); err != nil {
		return fmt.Errorf("preflight startup recovery cleanup: %w", err)
	}
	vaultMu.Lock()
	_, _, vaultErr := loadVault()
	vaultMu.Unlock()
	if vaultErr != nil {
		return fmt.Errorf("preflight vault reference cleanup: %w", vaultErr)
	}
	p, err := SnapshotProject(projectID)
	if err == nil {
		// Journal cleanup from the admitted project snapshot before stopping it.
		artifacts := pendingRemovalArtifacts(p)
		if err := validatePendingRemovalArtifacts(artifacts); err != nil {
			return fmt.Errorf("validate project cleanup artifacts: %w", err)
		}
		for serviceID, build := range p.Builds {
			if build.ArtifactID != "" {
				if _, err := buildArtifactDirectory(projectID, serviceID); err != nil {
					return fmt.Errorf("preflight static artifact cache for %s: %w", serviceID, err)
				}
			}
			if _, err := goBuildDirectory(projectID, serviceID); err != nil {
				return fmt.Errorf("preflight Go build artifacts for %s: %w", serviceID, err)
			}
		}
		if err := recordPendingProjectRemoval(projectID, artifacts); err != nil {
			return fmt.Errorf("record project cleanup before stop: %w", err)
		}
		if err := stopProjectAdmitted(projectID, token); err != nil {
			if clearErr := clearPendingProjectRemoval(projectID); clearErr != nil {
				return errors.Join(err, clearErr)
			}
			return err
		}
		if err := UnregisterProject(projectID); err != nil {
			if clearErr := clearPendingProjectRemoval(projectID); clearErr != nil {
				return errors.Join(err, clearErr)
			}
			return err
		}
	} else if _, lookupErr := GetProject(projectID); lookupErr == nil {
		return err
	}
	return finishPendingProjectRemoval(projectID)
}

func pendingRemovalPath() (string, error) {
	dir, err := core.GetStorageDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pending-project-removals.json"), nil
}

func pendingProjectRemovals() ([]string, error) {
	records, err := readPendingProjectRemovals()
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(records))
	for i := range records {
		ids[i] = records[i].ProjectID
	}
	return ids, nil
}

type pendingRemovalArtifact struct {
	ServiceID string `json:"serviceID"`
	Kind      string `json:"kind"`
}

const (
	pendingArtifactStatic  = "static"
	pendingArtifactGoBuild = "go-build"
)

type pendingProjectRemoval struct {
	ProjectID string                   `json:"projectID"`
	Artifacts []pendingRemovalArtifact `json:"artifacts,omitempty"`
}

func readPendingProjectRemovals() ([]pendingProjectRemoval, error) {
	path, err := pendingRemovalPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, fmt.Errorf("invalid pending project removal journal")
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, err
	}
	records := make([]pendingProjectRemoval, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		item = bytes.TrimSpace(item)
		if len(item) == 0 || (item[0] != '{' && item[0] != '"') {
			return nil, fmt.Errorf("invalid pending project removal record")
		}
		var record pendingProjectRemoval
		if item[0] == '"' {
			if err := json.Unmarshal(item, &record.ProjectID); err != nil {
				return nil, err
			}
		} else if err := json.Unmarshal(item, &record); err != nil {
			return nil, err
		}
		if uuid.Validate(record.ProjectID) != nil || seen[record.ProjectID] {
			return nil, fmt.Errorf("invalid pending project removal ID")
		}
		seen[record.ProjectID] = true
		if err := validatePendingRemovalArtifacts(record.Artifacts); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

func validPendingRemovalArtifact(artifact pendingRemovalArtifact) bool {
	return artifact.ServiceID != "" && !strings.ContainsRune(artifact.ServiceID, 0) && (artifact.Kind == pendingArtifactStatic || artifact.Kind == pendingArtifactGoBuild)
}

func validatePendingRemovalArtifacts(artifacts []pendingRemovalArtifact) error {
	seen := make(map[string]bool, len(artifacts))
	for _, artifact := range artifacts {
		key := artifact.ServiceID + "\x00" + artifact.Kind
		if !validPendingRemovalArtifact(artifact) || seen[key] {
			return fmt.Errorf("invalid pending artifact cleanup")
		}
		seen[key] = true
	}
	return nil
}

func writePendingRemovals(records []pendingProjectRemoval) error {
	for _, record := range records {
		if err := validatePendingRemovalArtifacts(record.Artifacts); err != nil {
			return err
		}
	}
	path, err := pendingRemovalPath()
	if err != nil {
		return err
	}
	data, err := json.Marshal(records)
	if err != nil {
		return err
	}
	return atomicWriteFile(path, data)
}

func pendingRemovalArtifacts(p *Project) []pendingRemovalArtifact {
	artifacts := make([]pendingRemovalArtifact, 0, len(p.Builds))
	for serviceID, build := range p.Builds {
		if serviceID == "" || strings.ContainsRune(serviceID, 0) {
			continue
		}
		if build.ArtifactID != "" {
			artifacts = append(artifacts, pendingRemovalArtifact{ServiceID: serviceID, Kind: pendingArtifactStatic})
		}
		artifacts = append(artifacts, pendingRemovalArtifact{ServiceID: serviceID, Kind: pendingArtifactGoBuild})
	}
	return artifacts
}

func containsProjectID(ids []string, id string) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

func recordPendingProjectRemoval(id string, artifacts []pendingRemovalArtifact) error {
	pendingRemovalMu.Lock()
	defer pendingRemovalMu.Unlock()
	records, err := readPendingProjectRemovals()
	if err != nil {
		return err
	}
	for i := range records {
		if records[i].ProjectID == id {
			records[i].Artifacts = artifacts
			return writePendingRemovals(records)
		}
	}
	return writePendingRemovals(append(records, pendingProjectRemoval{ProjectID: id, Artifacts: artifacts}))
}

func clearPendingProjectRemoval(id string) error {
	pendingRemovalMu.Lock()
	defer pendingRemovalMu.Unlock()
	records, err := readPendingProjectRemovals()
	if err != nil {
		return err
	}
	filtered := records[:0]
	for _, record := range records {
		if record.ProjectID != id {
			filtered = append(filtered, record)
		}
	}
	if len(filtered) == len(records) {
		return nil
	}
	return writePendingRemovals(filtered)
}

func finishPendingProjectRemoval(id string) error {
	records, err := readPendingProjectRemovals()
	if err != nil {
		return err
	}
	for _, record := range records {
		if record.ProjectID != id {
			continue
		}
		for _, artifact := range record.Artifacts {
			var cleanupErr error
			switch artifact.Kind {
			case pendingArtifactStatic:
				var directory string
				directory, cleanupErr = buildArtifactDirectory(id, artifact.ServiceID)
				if cleanupErr == nil {
					cleanupErr = process.RemoveStaticArtifactCache(directory)
				}
			case pendingArtifactGoBuild:
				var directory string
				directory, cleanupErr = goBuildDirectory(id, artifact.ServiceID)
				if cleanupErr == nil {
					cleanupErr = os.RemoveAll(directory)
				}
			}
			if cleanupErr != nil {
				return fmt.Errorf("retry artifact cleanup for %s: %w", artifact.ServiceID, cleanupErr)
			}
		}
	}
	if err := removeProjectRecoveryReference(id); err != nil {
		return fmt.Errorf("retry startup recovery cleanup: %w", err)
	}
	if err := removeProjectVaultConsumers(id); err != nil {
		return fmt.Errorf("retry vault reference cleanup: %w", err)
	}
	return clearPendingProjectRemoval(id)
}

// retryPendingProjectRemovals acquires registry.mu. LoadPersisted must call
// retryPendingProjectRemovalsLocked instead, because it already holds that lock.
func retryPendingProjectRemovals() error {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	return retryPendingProjectRemovalsLocked(registry)
}

// retryPendingProjectRemovalsLocked requires r.mu held by the caller. It does
// not invoke registry methods or acquire registry locks while that lock is held.
func retryPendingProjectRemovalsLocked(r *ProjectRegistry) error {
	ids, err := pendingProjectRemovals()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, registered := r.projects[id]; registered {
			if err := clearPendingProjectRemoval(id); err != nil {
				return err
			}
			continue
		}
		if err := finishPendingProjectRemoval(id); err != nil {
			return err
		}
	}
	return nil
}

// UpdateProjectConfig edits run settings for a stopped project. Editing a
// running project is rejected: the live process and its limits would
// silently disagree with the UI.
func UpdateProjectConfig(projectID string, cfg process.RunConfig) error {
	registry.mu.RLock()
	p, ok := registry.projects[projectID]
	if !ok {
		registry.mu.RUnlock()
		return fmt.Errorf("project %s not found", projectID)
	}
	pConfig := p.Config
	// Preserve Framework from the existing config if the incoming one is empty.
	// The frontend typically only sends RAM/CPU/port/script changes; losing
	// Framework would break Vite's --port/--strictPort recipe on next launch.
	if cfg.Framework == "" {
		cfg.Framework = pConfig.Run.Framework
	}
	pConfig.Run = cfg
	registry.mu.RUnlock()

	return UpdateProjectFullConfig(projectID, pConfig)
}

// UpdateProjectFullConfig edits full project settings (Run, Health, Publishing, Frontend).
func UpdateProjectFullConfig(projectID string, cfg ProjectConfig) error {
	return updateFullConfig(projectID, cfg, 0)
}

// UpdateProjectSettings rejects stale form submissions.
func UpdateProjectSettings(projectID string, cfg ProjectConfig, expectedRevision int64) error {
	return updateFullConfig(projectID, cfg, expectedRevision)
}

func updateFullConfig(projectID string, cfg ProjectConfig, expectedRevision int64) error {
	token, err := AcquireProjectAdmission(projectID, "settings edit")
	if err != nil {
		return err
	}
	defer token.Release()
	return changeProject(projectID, func(p *Project) error {
		if p.Status == StatusRunning || p.Status == StatusLaunching || p.ProcessStatus == "partial" || p.startupDone != nil || p.stopDone != nil || p.gateway != nil || p.serviceRuns != nil && p.ProcessStatus != "stopped" {
			return fmt.Errorf("stop the project before changing its settings")
		}
		if p.Deployment != nil && (p.Deployment.Status == "syncing" || p.Deployment.Status == "unknown") {
			return fmt.Errorf("reconcile or dismiss the unresolved frontend deployment before changing settings")
		}
		if expectedRevision != 0 && expectedRevision != p.ConfigRevision {
			return fmt.Errorf("settings changed elsewhere; reload before saving")
		}
		cfg.Run.Framework = p.Config.Run.Framework
		cfg = cloneProjectConfig(cfg)
		cfg.DockerLinks = p.Config.DockerLinks // Link edits use the daemon-verified API.
		if err := preserveServiceSettings(p.Config, &cfg); err != nil {
			return err
		}
		if err := cfg.NormalizeAndValidate(); err != nil {
			return err
		}
		if err := checkHostAllocation(projectID, &cfg, nil); err != nil {
			return err
		}
		old := p.Config.Publishing
		if old.TunnelID != "" && cfg.Publishing.Mode != PublishingModeNamed {
			mode := cfg.Publishing.Mode
			cfg.Publishing = old
			cfg.Publishing.Mode = mode
		}
		if old.TunnelID != "" && (cfg.Publishing.Hostname != old.Hostname || cfg.Publishing.AccountID != old.AccountID || cfg.Publishing.ConnectionID != old.ConnectionID) {
			return fmt.Errorf("this project has a provisioned domain; create a separate project for a different domain or account")
		}
		// Remote identity and ownership cannot be supplied by the webview.
		cfg.Publishing.TunnelID = old.TunnelID
		cfg.Publishing.DNSRecordID = old.DNSRecordID
		cfg.Publishing.OwnedTunnel = old.OwnedTunnel
		cfg.Publishing.OwnedDNS = old.OwnedDNS
		p.Config = cfg
		p.RunConfig = cfg.Run
		p.PublishingStatus = string(cfg.Publishing.Mode)
		p.ConfigRevision++
		return nil
	})
}

// Older settings clients edit Run/Health. Preserve the service model and map
// changes only for a single service; an ambiguous pair must never be collapsed.
func preserveServiceSettings(previous ProjectConfig, next *ProjectConfig) error {
	if len(previous.Services) == 0 {
		return nil
	}
	omitted := len(next.Services) == 0
	if omitted {
		if len(previous.Services) > 1 {
			return fmt.Errorf("service configuration is missing; reload before saving this application")
		}
		next.Services = cloneProjectConfig(previous).Services
		next.BackendEndpoint = cloneProjectConfig(previous).BackendEndpoint
		next.VercelDelivery = cloneProjectConfig(previous).VercelDelivery
	}
	if !reflect.DeepEqual(next.Services, previous.Services) {
		// Runtime source selection is independent of the legacy run fields.
		if len(next.Services) != 1 || len(previous.Services) != 1 {
			return nil
		}
		comparison := next.Services[0]
		comparison.RuntimeSelection = previous.Services[0].RuntimeSelection
		comparison.PreviewKind = previous.Services[0].PreviewKind
		comparison.EnvBindings = previous.Services[0].EnvBindings
		comparison.InheritEnvironment = previous.Services[0].InheritEnvironment
		if !reflect.DeepEqual(comparison, previous.Services[0]) {
			return nil
		}
	}
	if len(next.Services) > 1 {
		if next.Run != previous.Run {
			return fmt.Errorf("edit individual services to change a frontend/backend application's run configuration")
		}
		return nil
	}
	service := &next.Services[0]
	if next.Run.Port != previous.Run.Port {
		service.Port = next.Run.Port
	}
	if next.Run.MemoryMB != previous.Run.MemoryMB {
		service.MemoryMB = next.Run.MemoryMB
	}
	if next.Run.CPUCores != previous.Run.CPUCores {
		service.CPUCores = next.Run.CPUCores
	}
	if next.Run.ProjectPath != previous.Run.ProjectPath {
		return fmt.Errorf("service root cannot be changed through legacy run settings")
	}
	if next.Health != previous.Health {
		service.Health = next.Health
	}
	if next.Run.Runtime != previous.Run.Runtime || next.Run.ScriptName != previous.Run.ScriptName {
		if service.Runtime != ServiceRuntimeNode && service.Runtime != ServiceRuntimeBun {
			return fmt.Errorf("edit the structured service command to change this runtime")
		}
		if next.Run.Runtime != "node" && next.Run.Runtime != "bun" {
			return fmt.Errorf("legacy script settings support Node and Bun only")
		}
		executable := "npm"
		if next.Run.Runtime == "bun" {
			executable = "bun"
		}
		service.Runtime = ServiceRuntime(next.Run.Runtime)
		if service.Recipe != nil && service.Recipe.ID == "node-package" {
			service.Recipe.DevScript = next.Run.ScriptName
		} else {
			service.DevCommand = scannerCommand(scanner.PackageServiceCommand(executable, next.Run.Framework, next.Run.ScriptName))
		}
	}
	return nil
}

// SetProjectFrontend updates the Vercel frontend link for a project.
func SetProjectFrontend(projectID string, frontendCfg *FrontendConfig) error {
	if frontendCfg != nil {
		c := *frontendCfg
		frontendCfg = &c
		if err := c.NormalizeAndValidate(); err != nil {
			return err
		}
	}
	return changeProject(projectID, func(p *Project) error {
		// Toggling automation changes consent, not the identity of a remote build.
		if prior := p.Config.Frontend; prior != nil && frontendCfg != nil {
			same := *prior
			same.AutoSync = frontendCfg.AutoSync
			if reflect.DeepEqual(same, *frontendCfg) {
				if prior.AutoSync != frontendCfg.AutoSync {
					p.ConfigRevision++
					prior.AutoSync = frontendCfg.AutoSync
					if p.Deployment != nil && p.Deployment.ConfigRevision == p.ConfigRevision-1 {
						p.Deployment.ConfigRevision = p.ConfigRevision
					}
				}
				return nil
			}
		}
		p.Config.Frontend = frontendCfg
		p.ConfigRevision++
		p.Deployment = nil
		p.FrontendStatus = "unlinked"
		if frontendCfg != nil {
			p.FrontendStatus = "configured"
		}
		return nil
	})
}

// ClearNamedTunnelResources forgets only the resource IDs explicitly supplied
// by the caller after the provider deletion has succeeded. IDs and ownership
// are checked against the current configuration so a stale cleanup request
// cannot erase a newer tunnel configuration.
func ClearNamedTunnelResources(projectID, tunnelID, dnsRecordID string) error {
	if tunnelID == "" && dnsRecordID == "" {
		return fmt.Errorf("no named tunnel resources selected for cleanup")
	}
	return changeProject(projectID, func(p *Project) error {
		if p.Status == StatusRunning || p.Status == StatusLaunching || p.ProcessStatus == "stopping" {
			return fmt.Errorf("stop the project before removing named tunnel resources")
		}
		pub := &p.Config.Publishing
		if tunnelID != "" {
			if !pub.OwnedTunnel || pub.TunnelID != tunnelID {
				return fmt.Errorf("named tunnel cleanup is stale or the tunnel is not owned by this project")
			}
			pub.TunnelID = ""
			pub.OwnedTunnel = false
		}
		if dnsRecordID != "" {
			if !pub.OwnedDNS || pub.DNSRecordID != dnsRecordID {
				return fmt.Errorf("DNS cleanup is stale or the record is not owned by this project")
			}
			pub.DNSRecordID = ""
			pub.OwnedDNS = false
		}
		p.ConfigRevision++
		return nil
	})
}

// UpdateProjectFrontendStatus updates the runtime status of the frontend connection.
func UpdateProjectFrontendStatus(projectID, status string) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if p, ok := registry.projects[projectID]; ok {
		p.FrontendStatus = status
		p.Revision++
	}
}

func SnapshotProject(id string) (*Project, error) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	p, ok := registry.projects[id]
	if !ok {
		return nil, fmt.Errorf("project not found")
	}
	c := cloneProject(p)
	return &c, nil
}

// SnapshotManagedServiceResources validates both run identities under the registry lock.
func SnapshotManagedServiceResources(id, appRunID, serviceID, serviceRunID string) (*Project, bool) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	p := registry.projects[id]
	if p == nil || p.RunID != appRunID {
		return nil, false
	}
	run := p.serviceRuns[serviceID]
	if run == nil || run.runID != serviceRunID {
		return nil, false
	}
	c := cloneProject(p)
	return &c, true
}

func RetryPublishing(id string, onStatus func(string, string, string, error)) error {
	token, err := AcquireProjectAdmission(id, "publication retry")
	if err != nil {
		return err
	}
	defer token.Release()
	p, err := SnapshotProject(id)
	if err != nil {
		return err
	}
	if p.ProcessStatus != "running" || p.HealthStatus != "healthy" {
		return fmt.Errorf("backend must be running and healthy before retrying publication")
	}
	if p.Config.Publishing.Mode == PublishingModeOff {
		return fmt.Errorf("publishing is disabled")
	}
	if p.PublishingStatus == "connected" || p.PublishingStatus == "connecting" || p.PublishingStatus == "reconnecting" {
		return fmt.Errorf("publication is already active")
	}
	ready := make(chan struct{}, 1)
	ready <- struct{}{}
	UpdateProjectTunnelWithRunID(id, p.RunID, "CONNECTING", "")
	return startApplicationPublishing(id, p.RunID, ready, ApplicationCallbacks{OnTunnelStatus: onStatus})
}
