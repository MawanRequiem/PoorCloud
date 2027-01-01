package main

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"time"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"localcloud/engine/core"
	"localcloud/engine/keyring"
	"localcloud/engine/operations"
	"localcloud/engine/process"
	"localcloud/engine/projects"
	"localcloud/engine/scanner"
	"localcloud/engine/tunnel"
)

func (a *App) ListProjects() []projects.ProjectState {
	return projects.ListProjects()
}

func (a *App) StartProject(projectID string) error {
	return a.startProject(projectID, a.confirmHostWarning)
}

func (a *App) startProject(projectID string, confirm func(string) bool) error {
	if p, err := projects.SnapshotProject(projectID); err == nil && len(p.Config.Services) > 0 {
		cb := a.applicationCallbacks()
		cb.ConfirmHostWarning = confirm
		return projects.StartApplication(projectID, cb)
	}
	return projects.StartProjectWithResourceIdentity(projectID,
		func(projectID string, lines []string) {
			entries := process.GetProjectLogs(projectID)
			if len(entries) > len(lines) {
				entries = entries[len(entries)-len(lines):]
			}
			wailsRuntime.EventsEmit(a.appContext(), "process-log", map[string]interface{}{
				"projectID": projectID,
				"lines":     lines,
				"entries":   entries,
			})
		},
		func(projectID, runID string, ramMB int64, cpuPercent float64, timestamp int64, cpuAvailable bool) {
			wailsRuntime.EventsEmit(a.appContext(), "resource-usage", resourceUsagePayload(projectID, runID, "", ramMB, cpuPercent, timestamp, cpuAvailable))
		},
		func(projectID string, memoryLimit int64) {
			p, _ := projects.SnapshotProject(projectID)
			runID := ""
			if p != nil {
				runID = p.RunID
			}
			wailsRuntime.EventsEmit(a.appContext(), "process-oom", map[string]interface{}{
				"projectID":   projectID,
				"runID":       runID,
				"memoryLimit": memoryLimit,
			})
		},
		a.tunnelStatus,
		func(projectID, event string, data map[string]interface{}) {
			payload := map[string]interface{}{"projectID": projectID}
			for k, v := range data {
				payload[k] = v
			}
			switch event {
			case "command-started":
				event = "process-started"
			case "command-exit":
				if expected, _ := data["expected"].(bool); !expected {
					if code, ok := data["code"].(int); ok && code != 0 {
						serviceID, _ := payload["serviceID"].(string)
						a.recordAlert(projectID, serviceID, "exit", "Local process exited unexpectedly")
					}
				}
				event = "process-exit"
			case "command-limits":
				event = "process-limits"
			}
			wailsRuntime.EventsEmit(a.appContext(), event, payload)
		},
		confirm,
	)
}

func (a *App) confirmHostWarning(message string) bool {
	if a.ctx == nil || a.ctx.Err() != nil {
		return false
	}
	// Some Wails backends share one result channel for native message dialogs.
	a.hostDialogMu.Lock()
	defer a.hostDialogMu.Unlock()
	if a.ctx.Err() != nil {
		return false
	}
	answer, err := wailsRuntime.MessageDialog(a.ctx, wailsRuntime.MessageDialogOptions{
		Type: wailsRuntime.QuestionDialog, Title: "Host allocation warning",
		Message: message + "\n\nStart anyway?", Buttons: []string{"Yes", "No"},
		DefaultButton: "No", CancelButton: "No",
	})
	return err == nil && answer == "Yes"
}

func (a *App) GetProject(projectID string) (*projects.ProjectState, error) {
	states := projects.ListProjects()
	for _, s := range states {
		if s.ProjectID == projectID {
			return &s, nil
		}
	}
	return nil, fmt.Errorf("project %s not found", projectID)
}

func (a *App) GetProjectLogs(projectID string) []process.LogLineEntry {
	return process.ReplayLogs(projectID, "", false)
}

func (a *App) StopProject(projectID string) error {
	return projects.StopProject(projectID)
}

func (a *App) RemoveProject(projectID string) error {
	a.cancelFrontendSync(projectID)
	return projects.RemoveProject(projectID)
}

// UpdateProjectConfig edits run settings for a stopped project.
func (a *App) UpdateProjectConfig(projectID string, cfg process.RunConfig) error {
	return projects.UpdateProjectConfig(projectID, cfg)
}

// UpdateProjectFullConfig edits full project settings (Run, Health, Publishing, Frontend).
// This is the authoritative way for the UI to change any project configuration section.
func (a *App) UpdateProjectFullConfig(projectID string, cfg projects.ProjectConfig) error {
	if err := a.preparePublishing(&cfg); err != nil {
		return err
	}
	a.cancelFrontendSync(projectID)
	return projects.UpdateProjectFullConfig(projectID, cfg)
}

func (a *App) RegisterAndStartProject(scanResult *scanner.ScanResult, cfg process.RunConfig) (string, error) {
	pConfig := projects.ProjectConfig{
		Run:        cfg,
		Health:     projects.DefaultHealthConfig(),
		Publishing: projects.DefaultPublishingConfig(),
	}
	return a.RegisterAndStartProjectWithConfig(scanResult, pConfig)
}

func (a *App) RegisterAndStartProjectWithConfig(scanResult *scanner.ScanResult, cfg projects.ProjectConfig) (string, error) {
	if err := a.preparePublishing(&cfg); err != nil {
		return "", err
	}
	projectID, err := projects.RegisterProjectWithConfig(scanResult, cfg)
	if err != nil {
		return "", err
	}

	if err := a.StartProject(projectID); err != nil {
		// Surface launch failures to the UI; otherwise the card would be
		// stuck in "launching" with no feedback.
		wailsRuntime.EventsEmit(a.appContext(), "process-exit", map[string]interface{}{
			"projectID": projectID,
			"code":      -1,
			"reason":    err.Error(),
		})
	}

	return projectID, nil
}

func (a *App) SaveDefaultSettings(cfg core.AppConfig) error {
	return core.SaveConfig(&cfg)
}

func (a *App) ConnectFrontend(projectID string, cfg projects.FrontendConfig) error {
	if err := cfg.NormalizeAndValidate(); err != nil {
		return err
	}
	if p, err := projects.SnapshotProject(projectID); err == nil && reflect.DeepEqual(p.Config.Frontend, &cfg) {
		return nil
	}
	a.cancelFrontendSync(projectID)
	return projects.SetProjectFrontend(projectID, &cfg)
}

func (a *App) DisconnectFrontend(projectID string) error {
	a.cancelFrontendSync(projectID)
	return projects.SetProjectFrontend(projectID, nil)
}

// RemoveProjectPublishingResources explicitly deletes only Cloudflare
// resources provisioned by this project. Stopping a project and removing its
// local registration never perform this remote deletion implicitly.
func (a *App) RemoveProjectPublishingResources(projectID string) error {
	admission, err := projects.AcquireProjectAdmission(projectID, "publishing resource removal")
	if err != nil {
		return err
	}
	defer admission.Release()
	p, err := projects.SnapshotProject(projectID)
	if err != nil {
		return err
	}
	pub := p.Config.Publishing
	if !pub.OwnedTunnel && !pub.OwnedDNS {
		return fmt.Errorf("this project has no Cloudflare resources owned by LocalCloud")
	}
	if p.ProcessStatus != "stopped" && p.ProcessStatus != "idle" {
		return fmt.Errorf("stop the project before removing named tunnel resources")
	}
	if pub.OwnedTunnel && (pub.TunnelID == "" || pub.AccountID == "") {
		return fmt.Errorf("owned tunnel metadata is incomplete; refusing remote cleanup")
	}
	if pub.OwnedDNS && (pub.DNSRecordID == "" || pub.ZoneID == "") {
		return fmt.Errorf("owned DNS metadata is incomplete; refusing remote cleanup")
	}
	if pub.ConnectionID == "" {
		return fmt.Errorf("Cloudflare connection is missing; reconnect it before cleanup")
	}
	token, err := keyring.GetSecret("provider.cloudflare", pub.ConnectionID)
	if err != nil || token == "" {
		// Older projects used the unscoped service name. Keep this read-only
		// migration path while all new connections use provider.cloudflare.
		token, err = keyring.GetSecret("cloudflare", pub.ConnectionID)
	}
	if err != nil || token == "" {
		if err != nil {
			return fmt.Errorf("Cloudflare connection unavailable: %w", err)
		}
		return fmt.Errorf("Cloudflare connection credential is empty")
	}

	// Ensure a connector that raced with the stop path is gone before remote
	// deletion. The manager is keyed by project and generation-safe cleanup
	// prevents an older worker from removing a replacement.
	tunnel.StopTunnelForProject(projectID)
	ctx, cancel := context.WithTimeout(a.appContext(), 30*time.Second)
	defer cancel()
	client := tunnel.NewCloudflareClient("", nil)
	tunnelID, dnsID := "", ""
	if pub.OwnedTunnel {
		tunnelID = pub.TunnelID
	}
	if pub.OwnedDNS {
		dnsID = pub.DNSRecordID
	}
	if err := tunnel.RemoveOwnedNamedTunnelResources(ctx, client, tunnel.NamedTunnelParams{AccountID: pub.AccountID, APIToken: token, Domain: pub.Hostname, TunnelID: pub.TunnelID, ZoneID: pub.ZoneID, DNSRecordID: pub.DNSRecordID}, pub.OwnedTunnel, pub.OwnedDNS); err != nil {
		return err
	}
	if err := projects.ClearNamedTunnelResources(projectID, tunnelID, dnsID); err != nil {
		return err
	}
	if pub.OwnedTunnel {
		if err := keyring.DeleteSecret("tunnel", pub.TunnelID); err != nil {
			return fmt.Errorf("remote resources removed but local connector credential cleanup failed: %w", err)
		}
	}
	return nil
}

func (a *App) UpdateProjectSettings(projectID string, cfg projects.ProjectConfig, expectedRevision int64) error {
	if err := a.preparePublishing(&cfg); err != nil {
		return err
	}
	if err := projects.UpdateProjectSettings(projectID, cfg, expectedRevision); err != nil {
		return err
	}
	a.cancelFrontendSync(projectID)
	return nil
}

func (a *App) preparePublishing(cfg *projects.ProjectConfig) error {
	if err := cfg.NormalizeAndValidate(); err != nil {
		return err
	}
	if cfg.Publishing.Mode != projects.PublishingModeNamed {
		return nil
	}
	token, err := keyring.GetSecret("provider.cloudflare", cfg.Publishing.ConnectionID)
	if err != nil || token == "" {
		// Read-only compatibility for projects created before provider-scoped
		// keyring services were introduced.
		token, err = keyring.GetSecret("cloudflare", cfg.Publishing.ConnectionID)
	}
	if err != nil || token == "" {
		return fmt.Errorf("select an available Cloudflare connection")
	}
	ctx, cancel := context.WithTimeout(a.appContext(), 30*time.Second)
	defer cancel()
	account, zone, err := tunnel.NewCloudflareClient("", nil).ResolveHostname(ctx, token, cfg.Publishing.Hostname)
	if err != nil {
		return err
	}
	cfg.Publishing.AccountID = account
	cfg.Publishing.ZoneID = zone
	return nil
}

func (a *App) RetryPublishing(id string) error {
	return projects.RetryPublishing(id, a.tunnelStatus)
}

// StopPublishing cancels only publication for the project, leaving services running.
func (a *App) StopPublishing(projectID string) error {
	return projects.StopPublishing(projectID)
}

// StartApplication launches a configured standalone service or ordered
// frontend/backend pair and emits service-aware events.
func (a *App) StartApplication(projectID string) error {
	cb := a.manualApplicationCallbacks()
	cb.BuildMissing = true
	return projects.StartApplication(projectID, cb)
}

func (a *App) StopApplication(projectID string) error {
	return projects.StopApplication(projectID)
}

func (a *App) StartService(projectID, serviceID string) error {
	return projects.StartService(projectID, serviceID, a.manualApplicationCallbacks())
}

func (a *App) StopService(projectID, serviceID string) error {
	return projects.StopService(projectID, serviceID)
}

func (a *App) PrepareLiveLimits(request projects.LiveLimitRequest) (projects.LiveLimitImpact, error) {
	return projects.PrepareLiveLimits(request)
}

func (a *App) ApplyLiveLimits(request projects.LiveLimitRequest) error {
	return projects.ApplyLiveLimits(request)
}

func (a *App) RestartWithLimits(request projects.LiveLimitRequest) error {
	return projects.RestartWithLimits(request, a.manualApplicationCallbacks())
}

func (a *App) StartApplicationOperation(projectID string, expectedRevision int64) (*operations.OperationState, error) {
	state, err := projects.StartApplicationOperation(projectID, expectedRevision, a.manualApplicationCallbacks())
	return &state, err
}

func (a *App) PublishApplicationOperation(projectID string, expectedRevision int64) (*operations.OperationState, error) {
	state, err := projects.PublishApplicationOperation(projectID, expectedRevision, a.manualApplicationCallbacks())
	return &state, err
}

func (a *App) InstallConnectorOperation() (*operations.OperationState, error) {
	state, err := projects.InstallConnectorOperation()
	return &state, err
}

func (a *App) StartServiceOperation(projectID, serviceID string, expectedRevision int64) (*operations.OperationState, error) {
	state, err := projects.StartServiceOperation(projectID, serviceID, expectedRevision, a.manualApplicationCallbacks())
	return &state, err
}

func (a *App) BuildService(projectID, serviceID string, expectedRevision int64) (*operations.OperationState, error) {
	state, err := projects.BuildService(projectID, serviceID, expectedRevision)
	return &state, err
}

func (a *App) StartPreview(projectID, serviceID string, expectedRevision int64) (*projects.PreviewState, error) {
	state, err := projects.StartPreview(a.appContext(), projectID, serviceID, expectedRevision, a.confirmHostWarning)
	return &state, err
}

func (a *App) StopPreview(projectID, serviceID string) error {
	return projects.StopService(projectID, serviceID)
}

func (a *App) GetOperation(operationID string) (*operations.OperationState, error) {
	state, err := projects.GetProjectOperation(operationID)
	return &state, err
}

func (a *App) CancelOperation(operationID string) error {
	return projects.CancelProjectOperation(operationID)
}

func (a *App) ListVaultSecrets() ([]projects.VaultItem, error) { return projects.ListVaultSecrets() }
func (a *App) CreateVaultSecret(name, value string, mode keyring.StorageMode) (projects.VaultItem, error) {
	return projects.CreateVaultSecret(name, value, mode)
}
func (a *App) RotateVaultSecret(id, value string, version int64, consumers []projects.VaultConsumer) (projects.VaultItem, error) {
	return projects.RotateVaultSecret(id, value, version, consumers)
}
func (a *App) BindVaultSecret(id string, consumer projects.VaultConsumer) error {
	return projects.BindVaultSecret(id, consumer)
}

func (a *App) RevokeVaultSecret(id string, consumer projects.VaultConsumer) error {
	return projects.RevokeVaultSecret(id, consumer)
}
func (a *App) ListProjectActivity(projectID, journal string) ([]core.Activity, error) {
	if _, err := projects.SnapshotProject(projectID); err != nil {
		return nil, err
	}
	return core.ListActivity(journal, projectID)
}

func (a *App) ListNotifications() ([]core.Notification, error) { return core.ListNotifications() }
func (a *App) MarkNotificationsRead() error                    { return core.MarkNotificationsRead() }

func (a *App) WriteServiceSecret(request projects.ServiceSecretWriteRequest) (*projects.ServiceSecretRecord, error) {
	record, err := projects.SetServiceSecret(request)
	return &record, err
}

// prepareComposeImport uses only the native pick, never caller-supplied roots.
// The caller holds importRootMu.
func (a *App) prepareComposeImport(path string, services []projects.ServiceConfig) (*scanner.ApplicationScanResult, projects.ProjectConfig, error) {
	if path == "" || path != a.importCompose {
		return nil, projects.ProjectConfig{}, fmt.Errorf("select the Compose file again")
	}
	root := filepath.Dir(path)
	scan := &scanner.ApplicationScanResult{Name: filepath.Base(root), RootDir: root}
	cfg := projects.ProjectConfig{Services: append([]projects.ServiceConfig(nil), services...)}
	for i := range cfg.Services {
		service := &cfg.Services[i]
		if service.RuntimeKind != projects.RuntimeKindDocker || service.Docker == nil {
			return nil, projects.ProjectConfig{}, fmt.Errorf("Compose import requires Docker services")
		}
		definition := *service.Docker
		definition.AuthorizedComposePaths = []string{path}
		service.Docker, service.RootDir = &definition, root
		service.BindAddress, service.PublicBindConfirmed = "127.0.0.1", false
	}
	cfg, err := projects.PrepareApplicationConfig(scan, cfg)
	return scan, cfg, err
}

func (a *App) ReviewComposeImport(path string, services []projects.ServiceConfig) ([]projects.DockerReview, error) {
	a.importRootMu.Lock()
	_, cfg, err := a.prepareComposeImport(path, services)
	a.importRootMu.Unlock()
	if err != nil {
		return nil, err
	}
	reviews := make([]projects.DockerReview, 0, len(cfg.Services))
	for _, service := range cfg.Services {
		review, err := projects.ReviewDockerService(a.appContext(), service, cfg)
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", service.ServiceID, err)
		}
		reviews = append(reviews, review)
	}
	return reviews, nil
}

func (a *App) SaveComposeImport(path string, services []projects.ServiceConfig) (string, error) {
	a.importRootMu.Lock()
	defer a.importRootMu.Unlock()
	scan, cfg, err := a.prepareComposeImport(path, services)
	if err != nil {
		return "", err
	}
	for _, service := range cfg.Services {
		review, err := projects.ReviewDockerService(a.appContext(), service, cfg)
		if err != nil {
			return "", fmt.Errorf("service %s: %w", service.ServiceID, err)
		}
		if service.Docker.ReviewFingerprint != review.Fingerprint {
			return "", fmt.Errorf("service %s changed since review; review it again before saving", service.ServiceID)
		}
	}
	id, err := projects.RegisterApplicationWithConfig(scan, cfg)
	if err == nil {
		a.importCompose = ""
	}
	return id, err
}

func (a *App) ReviewProjectDocker(projectID string, revision int64) ([]projects.DockerReview, error) {
	p, err := projects.SnapshotProject(projectID)
	if err != nil {
		return nil, err
	}
	if p.ConfigRevision != revision || p.ProcessStatus != "stopped" {
		return nil, fmt.Errorf("stop the project and reload its settings before reviewing Docker")
	}
	var reviews []projects.DockerReview
	for _, service := range p.Config.Services {
		if service.Docker == nil {
			continue
		}
		review, err := projects.ReviewDockerService(a.appContext(), service, p.Config)
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", service.ServiceID, err)
		}
		reviews = append(reviews, review)
	}
	return reviews, nil
}

func (a *App) SaveProjectDockerReview(projectID string, revision int64, reviewed []projects.DockerReview) error {
	current, err := a.ReviewProjectDocker(projectID, revision)
	if err != nil {
		return err
	}
	if len(current) == 0 || !reflect.DeepEqual(current, reviewed) {
		return fmt.Errorf("Docker service changed since review; review it again before saving")
	}
	p, err := projects.SnapshotProject(projectID)
	if err != nil {
		return err
	}
	if p.ConfigRevision != revision {
		return fmt.Errorf("settings changed elsewhere; reload before saving")
	}
	for i := range p.Config.Services {
		for _, review := range current {
			if service := &p.Config.Services[i]; service.ServiceID == review.ServiceID {
				service.Docker.ReviewFingerprint = review.Fingerprint
			}
		}
	}
	return projects.UpdateProjectSettings(projectID, p.Config, revision)
}

// SaveApplication registers reviewed local services without executing them.
func (a *App) SaveApplication(root string, cfg projects.ProjectConfig) (string, error) {
	scan, err := scanner.ScanApplication(root)
	if err != nil {
		return "", err
	}
	cfg.Run.ProjectPath = scan.RootDir
	// Outside roots may only come from the separate native folder picker.
	a.importRootMu.Lock()
	defer a.importRootMu.Unlock()
	cfg.AuthorizedRoots = nil
	if a.importRoot != "" {
		for _, service := range cfg.Services {
			if service.RootDir == a.importRoot {
				cfg.AuthorizedRoots = []string{a.importRoot}
				break
			}
		}
	}
	for i := range cfg.Services {
		cfg.Services[i].BindAddress = "127.0.0.1"
		cfg.Services[i].PublicBindConfirmed = false
	}
	cfg, err = projects.PrepareApplicationConfig(scan, cfg)
	if err != nil {
		return "", err
	}
	if err := a.preparePublishing(&cfg); err != nil {
		return "", err
	}
	id, err := projects.RegisterApplicationWithConfig(scan, cfg)
	if err == nil {
		a.importRoot = ""
	}
	return id, err
}

// RegisterAndStartApplication is the application-oriented counterpart to the
// legacy single-project registration method.
func (a *App) RegisterAndStartApplication(scan *scanner.ApplicationScanResult, cfg projects.ProjectConfig) (string, error) {
	var err error
	cfg, err = projects.PrepareApplicationConfig(scan, cfg)
	if err != nil {
		return "", err
	}
	if err := a.preparePublishing(&cfg); err != nil {
		return "", err
	}
	id, err := projects.RegisterApplicationWithConfig(scan, cfg)
	if err != nil {
		return "", err
	}
	if err := a.StartApplication(id); err != nil {
		return id, err
	}
	return id, nil
}

type DockerInfrastructure struct {
	Objects          []projects.DockerObject `json:"objects"`
	ComposeAvailable bool                    `json:"composeAvailable"`
}

func (a *App) ListDockerInfrastructure() (DockerInfrastructure, error) {
	objects, compose, err := projects.ReadDockerInfrastructure(a.appContext())
	return DockerInfrastructure{Objects: objects, ComposeAvailable: compose}, err
}

func (a *App) SetDockerLink(projectID string, object projects.DockerObject, linked bool) error {
	return projects.SetDockerLink(a.appContext(), projectID, object, linked)
}

func (a *App) SetDockerLinkStartup(projectID string, object projects.DockerObject, enabled bool) error {
	return projects.SetDockerLinkStartup(a.appContext(), projectID, object, enabled)
}

func (a *App) DockerContainerAction(object projects.DockerObject, action string) error {
	return projects.DockerContainerAction(a.appContext(), object, action)
}

func (a *App) ReadDockerContainerDetails(object projects.DockerObject) (projects.DockerContainerDetails, error) {
	return projects.ReadDockerContainerDetails(a.appContext(), object)
}

func (a *App) PrepareGitDeployment(projectID string, serviceIDs []string, branch, remote string, revision int64) (projects.GitUpdate, error) {
	return projects.PrepareGitDeployment(a.appContext(), projectID, serviceIDs, branch, remote, revision)
}

func (a *App) ApplyGitDeployment(reviewID string) error {
	return projects.ApplyGitDeployment(a.appContext(), reviewID, a.manualApplicationCallbacks())
}

func (a *App) ReconcileURLAction(projectID, actionID string, revision, generation int64, delivered bool) error {
	return projects.ReconcileURLAction(projectID, actionID, revision, generation, delivered)
}

func (a *App) RunURLActions(projectID string, revision int64) ([]projects.URLActionResult, error) {
	return projects.RunURLActions(a.appContext(), projectID, revision)
}

func (a *App) GetServiceLogs(projectID, serviceID string) []process.LogLineEntry {
	return process.ReplayLogs(projectID, serviceID, true)
}

func (a *App) manualApplicationCallbacks() projects.ApplicationCallbacks {
	cb := a.applicationCallbacks()
	cb.ConfirmHostWarning = a.confirmHostWarning
	return cb
}

func resourceUsagePayload(projectID, runID, serviceRunID string, ram int64, cpu float64, ts int64, cpuAvailable bool) map[string]interface{} {
	return map[string]interface{}{
		"projectID":    projectID,
		"runID":        runID,
		"serviceRunID": serviceRunID,
		"ramMB":        ram,
		"ramAvailable": true,
		"cpuPercent":   cpu,
		"cpuAvailable": cpuAvailable,
		"timestamp":    ts,
	}
}

func resourceUsageSnapshot(p *projects.Project, runID, serviceRunID string) (map[string]interface{}, bool) {
	if p == nil || p.RunID != runID {
		return nil, false
	}
	payload := resourceUsagePayload(p.ProjectID, p.RunID, serviceRunID, p.RamMB, p.CpuPercent, 0, p.CpuAvailable)
	payload["ramAvailable"] = p.RamAvailable
	return payload, true
}

func (a *App) applicationCallbacks() projects.ApplicationCallbacks {
	return projects.ApplicationCallbacks{
		OnLog: func(projectID, serviceID string, lines []string) {
			entries := process.GetServiceLogs(projectID, serviceID)
			if len(entries) > len(lines) {
				entries = entries[len(entries)-len(lines):]
			}
			wailsRuntime.EventsEmit(a.appContext(), "process-log", map[string]interface{}{
				"projectID": projectID,
				"serviceID": serviceID,
				"lines":     lines,
				"entries":   entries,
			})
		},
		OnResource: func(projectID, serviceID, appRunID, serviceRunID string, ramMB int64, cpuPercent float64, timestamp int64) {
			if p, ok := projects.SnapshotManagedServiceResources(projectID, appRunID, serviceID, serviceRunID); ok {
				if payload, ok := resourceUsageSnapshot(p, appRunID, serviceRunID); ok {
					payload["timestamp"] = timestamp
					wailsRuntime.EventsEmit(a.appContext(), "service-resource-usage", map[string]interface{}{"projectID": projectID, "serviceID": serviceID, "runID": appRunID, "ramMB": ramMB, "cpuPercent": cpuPercent, "timestamp": timestamp})
					wailsRuntime.EventsEmit(a.appContext(), "resource-usage", payload)
				}
			}
		},
		OnOOM: func(projectID, serviceID string, memoryLimit int64) {
			a.recordAlert(projectID, serviceID, "oom", "Service exceeded its memory limit")
			p, _ := projects.SnapshotProject(projectID)
			runID := ""
			if p != nil {
				runID = p.RunID
			}
			wailsRuntime.EventsEmit(a.appContext(), "process-oom", map[string]interface{}{
				"projectID":   projectID,
				"serviceID":   serviceID,
				"runID":       runID,
				"memoryLimit": memoryLimit,
			})
		},
		OnTunnelStatus: a.tunnelStatus,
		OnLifecycle: func(projectID, serviceID, event string, data map[string]interface{}) {
			switch event {
			case "command-started", "command-limits":
				status := "started"
				if event == "command-limits" {
					status, _ = data["status"].(string)
				}
				_ = core.RecordActivity("events", core.Activity{ProjectID: projectID, ServiceID: serviceID, Kind: event, Status: status})
			case "command-oom":
				_ = core.RecordActivity("events", core.Activity{ProjectID: projectID, ServiceID: serviceID, Kind: event, Status: "failed"})
			case "command-exit":
				status := "exited"
				if expected, _ := data["expected"].(bool); expected {
					status = "stopped"
				} else if code, _ := data["code"].(int); code != 0 {
					status = "failed"
				}
				_ = core.RecordActivity("events", core.Activity{ProjectID: projectID, ServiceID: serviceID, Kind: event, Status: status})
			}
			if event == "service-retry-failed" {
				wailsRuntime.EventsEmit(a.appContext(), "recovery-status", map[string]any{"projectID": projectID, "error": true, "message": fmt.Sprintf("%s: %v", serviceID, data["reason"])})
				return
			}
			payload := map[string]interface{}{"projectID": projectID, "serviceID": serviceID}
			for key, value := range data {
				payload[key] = value
			}
			switch event {
			case "command-started":
				event = "process-started"
			case "command-exit":
				if expected, _ := data["expected"].(bool); !expected {
					if code, ok := data["code"].(int); ok && code != 0 {
						serviceID, _ := payload["serviceID"].(string)
						a.recordAlert(projectID, serviceID, "exit", "Local process exited unexpectedly")
					}
				}
				event = "process-exit"
			case "command-limits":
				event = "process-limits"
			}
			wailsRuntime.EventsEmit(a.appContext(), event, payload)
		},
	}
}
