package main

import (
	"encoding/json"
	"fmt"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"localcloud/engine/projects"
	"strings"
)

// BringOnline uses saved publishing modes only. One broken project must not block the rest.
func (a *App) BringOnline(ids []string) map[string]string {
	return a.bringProjectsOnline(ids, a.confirmHostWarning)
}

// RecoverProjects starts saved projects without prompting for host overrides.
func (a *App) RecoverProjects(ids []string) map[string]string {
	return a.bringProjectsOnline(ids, nil)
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
	return a.startProject(id, confirm)
}

func (a *App) tunnelStatus(id, status, url string, err error) {
	message := ""
	if err != nil {
		message = err.Error()
	}
	wailsRuntime.EventsEmit(a.appContext(), "tunnel-status", map[string]any{"projectID": id, "status": status, "url": url, "error": message})
	if status == "CONNECTED" && err == nil {
		go a.autoSync(id)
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
