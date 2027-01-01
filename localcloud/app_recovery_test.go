package main

import (
	"context"
	"reflect"
	"testing"

	"localcloud/engine/core"
	"localcloud/engine/projects"
)

func TestRecoveryPriorityAndCancellation(t *testing.T) {
	settings := core.RecoveryConfig{Projects: []core.RecoveryProject{
		{ProjectID: "low", Priority: "low"}, {ProjectID: "high", Priority: "high"},
		{ProjectID: "normal", Priority: "normal"}, {ProjectID: "critical", Priority: "critical"},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var attempted []string
	results := runRecovery(ctx, settings, func(ctx context.Context, id string) error {
		attempted = append(attempted, id)
		if id == "high" {
			cancel()
		}
		return ctx.Err()
	})
	if !reflect.DeepEqual(attempted, []string{"critical", "high"}) || results["critical"] != "" || results["high"] == "" || results["normal"] == "" || results["low"] == "" {
		t.Fatalf("attempted=%v results=%v", attempted, results)
	}
}

func TestAutomaticDeployRequiresFreshVerifiedTunnel(t *testing.T) {
	const origin = "https://green-bird.trycloudflare.com"
	p := projects.Project{ProcessStatus: "running", HealthStatus: "healthy", PublishingStatus: "connected", TunnelStatus: "CONNECTED", TunnelURL: origin, PublicHealth: projects.PublicBackendHealth{Status: "healthy", URL: origin}}
	p.Config.Publishing.Mode = projects.PublishingModeTemporary
	p.Config.Frontend = &projects.FrontendConfig{Target: projects.FrontendTargetProduction}
	if autoEndpoint(&p) != "" {
		t.Fatal("manual link auto-deployed")
	}
	p.Config.Frontend.AutoSync = true
	if autoEndpoint(&p) != origin {
		t.Fatal("fresh tunnel ignored")
	}
	p.Deployment = &projects.FrontendDeployment{Status: "deployed", EndpointSnapshot: `{"BrowserURL":"https://green-bird.trycloudflare.com"}`}
	if autoEndpoint(&p) != "" {
		t.Fatal("duplicate deployment")
	}
	p.TunnelURL = "https://new-bird.trycloudflare.com"
	if autoEndpoint(&p) != "" {
		t.Fatal("previous health trusted")
	}
	p.PublicHealth.URL = p.TunnelURL
	if autoEndpoint(&p) != p.TunnelURL {
		t.Fatal("rotation ignored")
	}
	p.Config.Publishing.Mode = projects.PublishingModeNamed
	if autoEndpoint(&p) != "" {
		t.Fatal("named tunnel auto-deployed")
	}
}

func TestBringOnlineIsolatesMissingProjects(t *testing.T) {
	a := NewApp()
	result := a.BringOnline([]string{"missing-a", "missing-b", "missing-a"})
	if len(result) != 2 || result["missing-a"] == "" || result["missing-b"] == "" {
		t.Fatal(result)
	}
	p := projects.Project{ProcessStatus: "running", Config: projects.ProjectConfig{Publishing: projects.PublishingConfig{Mode: projects.PublishingModeOff}}}
	if err := a.bringOnline(&p, nil); err != nil {
		t.Fatal(err)
	}
}
