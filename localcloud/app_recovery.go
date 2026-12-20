package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"localcloud/engine/core"
	"localcloud/engine/projects"
)

// BringOnline uses saved publishing modes only. One broken project must not block the rest.
func (a *App) BringOnline(ids []string) map[string]string {
	return a.bringProjectsOnline(ids, a.confirmHostWarning)
}

// RecoverProjects starts persisted recovery members, not the dashboard selection.
func (a *App) RecoverProjects() (map[string]string, error) {
	cfg, err := core.LoadConfig()
	if err != nil || cfg.Recovery == nil {
		return nil, err
	}
	a.recoveryMu.Lock()
	if a.recoveryCancel != nil {
		a.recoveryMu.Unlock()
		return nil, fmt.Errorf("recovery is already running")
	}
	ctx, cancel := context.WithCancel(a.appContext())
	a.recoveryCancel = cancel
	a.recoveryMu.Unlock()
	defer func() {
		cancel()
		a.recoveryMu.Lock()
		a.recoveryCancel = nil
		a.recoveryMu.Unlock()
	}()
	return runRecovery(ctx, *cfg.Recovery, a.recoverProject), nil
}

func (a *App) CancelRecovery() {
	a.recoveryMu.Lock()
	defer a.recoveryMu.Unlock()
	if a.recoveryCancel != nil {
		a.recoveryCancel()
	}
}

func runRecovery(ctx context.Context, settings core.RecoveryConfig, start func(context.Context, string) error) map[string]string {
	priority := map[string]int{"critical": 0, "high": 1, "normal": 2, "low": 3}
	members := slices.Clone(settings.Projects)
	slices.SortStableFunc(members, func(a, b core.RecoveryProject) int { return priority[a.Priority] - priority[b.Priority] })
	if settings.DelaySeconds > 0 && len(members) > 0 {
		timer := time.NewTimer(time.Duration(settings.DelaySeconds) * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
	}
	results := make(map[string]string, len(members))
	for _, member := range members {
		err := ctx.Err()
		if err == nil {
			err = start(ctx, member.ProjectID)
		}
		results[member.ProjectID] = ""
		if err != nil {
			results[member.ProjectID] = err.Error()
		}
	}
	return results
}

func (a *App) recoverProject(ctx context.Context, id string) error {
	p, err := projects.SnapshotProject(id)
	if err != nil {
		return err
	}
	if p.NeedsAttention {
		return fmt.Errorf("review project settings: %s", p.AttentionReason)
	}
	if len(p.Config.Services) > 0 && (p.ProcessStatus == "stopped" || p.ProcessStatus == "failed") {
		// Restore a static frontend before publication, without running a build.
		// PreviewKindCommand also marks legacy dev services that support preview;
		// leave their existing recovery path unchanged.
		for _, service := range p.Config.Services {
			if service.PreviewKind != projects.PreviewKindStatic {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, err := projects.StartPreview(ctx, id, service.ServiceID, p.ConfigRevision); err != nil {
				return err
			}
			if p.Config.Publishing.Mode != projects.PublishingModeOff && ctx.Err() == nil {
				return a.RetryPublishing(id)
			}
			return ctx.Err()
		}
		cb := a.applicationCallbacks()
		cb.RetryFailedServices = true
		start := projects.StartApplicationOperation
		if p.Config.Publishing.Mode != projects.PublishingModeOff {
			start = projects.PublishApplicationOperation
		}
		state, err := start(id, p.ConfigRevision, cb)
		if err != nil {
			return err
		}
		return projects.WaitForProjectOperation(ctx, state.ID)
	}
	if err := a.bringOnlineContext(ctx, p, nil); err != nil {
		return err
	}
	return waitForRecoveryHealth(ctx, p)
}

func waitForRecoveryHealth(ctx context.Context, p *projects.Project) error {
	id := p.ProjectID
	wait, cancel := context.WithTimeout(ctx, time.Duration(max(45, p.Config.Health.StartupSeconds))*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		p, err := projects.SnapshotProject(id)
		if err != nil {
			return err
		}
		if p.ProcessStatus == "running" && p.HealthStatus == "healthy" {
			return nil
		}
		if p.ProcessStatus == "failed" || p.ProcessStatus == "stopped" || p.ProcessStatus == "stopping" || p.HealthStatus == "unhealthy" {
			return fmt.Errorf("project did not become healthy (%s)", p.ProcessStatus)
		}
		select {
		case <-wait.Done():
			return fmt.Errorf("waiting for project readiness: %w", wait.Err())
		case <-ticker.C:
		}
	}
}

func (a *App) bringProjectsOnline(ids []string, confirm func(string) bool) map[string]string {
	results := make(map[string]string)
	for _, id := range ids {
		if _, seen := results[id]; seen {
			continue
		}
		results[id] = ""
		p, err := projects.SnapshotProject(id)
		if err == nil {
			err = a.bringOnline(p, confirm)
		}
		if err != nil {
			results[id] = err.Error()
		}
	}
	return results
}

func (a *App) bringOnline(p *projects.Project, confirm func(string) bool) error {
	return a.bringOnlineContext(a.appContext(), p, confirm)
}

func (a *App) bringOnlineContext(ctx context.Context, p *projects.Project, confirm func(string) bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := p.ProjectID
	if p.NeedsAttention {
		return fmt.Errorf("review project settings: %s", p.AttentionReason)
	}
	switch p.ProcessStatus {
	case "starting":
		return nil
	case "stopping":
		return fmt.Errorf("wait for the project to stop")
	case "partial":
		return fmt.Errorf("some services are stopped; check service health before publishing")
	case "running":
		if p.Config.Publishing.Mode == projects.PublishingModeOff {
			return nil
		}
		switch p.PublishingStatus {
		case "connected":
			go a.autoSync(id)
			return nil
		case "connecting", "reconnecting":
			return nil
		}
		return a.RetryPublishing(id)
	}
	if len(p.Config.Services) > 0 && p.Config.Publishing.Mode != projects.PublishingModeOff {
		cb := a.applicationCallbacks()
		cb.ConfirmHostWarning = confirm
		_, err := projects.PublishApplicationOperation(id, p.ConfigRevision, cb)
		return err
	}
	if err := a.startProject(id, confirm); err != nil {
		return err
	}
	if len(p.Config.Services) == 0 && p.Config.Publishing.Mode != projects.PublishingModeOff {
		if err := waitForRecoveryHealth(ctx, p); err != nil {
			return err
		}
		return a.RetryPublishing(id)
	}
	return nil
}

func (a *App) tunnelStatus(id, status, url string, err error) {
	message := ""
	if err != nil {
		message = err.Error()
		a.recordAlert(id, "", "tunnel", "Public tunnel connection failed")
	}
	wailsRuntime.EventsEmit(a.appContext(), "tunnel-status", map[string]any{"projectID": id, "status": status, "url": url, "error": message})
	if status == "CONNECTED" && err == nil {
		go func() {
			defer a.autoSync(id)
			if !projects.WaitForProjectIdle(a.appContext(), id) {
				return
			}
			p, err := projects.SnapshotProject(id)
			if err != nil || len(p.Config.URLActions) == 0 {
				return
			}
			results, err := projects.RunURLActions(a.appContext(), id, p.ConfigRevision)
			if err != nil {
				wailsRuntime.EventsEmit(a.appContext(), "recovery-status", map[string]any{"projectID": id, "error": true, "message": err.Error()})
				return
			}
			for _, result := range results {
				if result.Status != "succeeded" {
					wailsRuntime.EventsEmit(a.appContext(), "recovery-status", map[string]any{"projectID": id, "error": true, "message": result.ID + ": " + result.Status})
				}
			}
		}()
	}
}

func autoEndpoint(p *projects.Project) string {
	f := p.Config.Frontend
	if f == nil || !f.AutoSync || p.Config.Publishing.Mode != projects.PublishingModeTemporary ||
		p.Config.VercelDelivery != nil && p.Config.VercelDelivery.DeliveryMode == projects.VercelDeliveryStatic ||
		p.Config.BackendEndpoint != nil && p.Config.BackendEndpoint.Mode != projects.EndpointModeTunnel ||
		p.TunnelStatus != "CONNECTED" || p.PublicHealth.Status != "healthy" || p.PublicHealth.URL != p.TunnelURL || !strings.HasSuffix(p.TunnelURL, ".trycloudflare.com") {
		return ""
	}
	endpoint, err := frontendBackendURL(p)
	if err != nil {
		return ""
	}
	if d := p.Deployment; d != nil && (d.Status == "deployed" || d.Status == "succeeded") && deploymentMatches(p, endpoint) {
		return ""
	}
	return endpoint
}

func (a *App) autoSync(id string) {
	// Publication owns admission until its readiness callback returns.
	if !projects.WaitForProjectIdle(a.appContext(), id) {
		return
	}
	p, err := projects.SnapshotProject(id)
	if err != nil || autoEndpoint(p) == "" {
		return
	}
	_, err = a.syncFrontend(id, true)
	if err != nil {
		wailsRuntime.EventsEmit(a.appContext(), "recovery-status", map[string]any{"projectID": id, "error": true, "message": err.Error()})
	}
}

func deploymentMatches(p *projects.Project, endpoint string) bool {
	var previous projects.ServiceEndpointResolution
	d := p.Deployment
	return d != nil && d.ConfigRevision == p.ConfigRevision && json.Unmarshal([]byte(d.EndpointSnapshot), &previous) == nil && previous.BrowserURL == endpoint
}
