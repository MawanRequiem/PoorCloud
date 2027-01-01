package main

import (
	"localcloud/engine/projects"
	"testing"
)

func TestFrontendBackendURLRequiresSelectedPublicEndpoint(t *testing.T) {
	connected := projects.Project{HealthStatus: "healthy", PublishingStatus: "connected", TunnelStatus: "CONNECTED", TunnelURL: "https://api.example.com"}
	if got, err := frontendBackendURL(&connected); err != nil || got != connected.TunnelURL {
		t.Fatalf("connected backend: %q %v", got, err)
	}
	local := connected
	local.Config.BackendEndpoint = &projects.BackendEndpointConfig{Mode: projects.EndpointModeLocal}
	if _, err := frontendBackendURL(&local); err == nil {
		t.Fatal("local mode was deployable")
	}
	disconnected := connected
	disconnected.TunnelStatus = "DISCONNECTED"
	if _, err := frontendBackendURL(&disconnected); err == nil {
		t.Fatal("stale tunnel was deployable")
	}
	external := projects.Project{Config: projects.ProjectConfig{BackendEndpoint: &projects.BackendEndpointConfig{Mode: projects.EndpointModeExternal, EndpointURL: "https://api.example.com"}}}
	if got, err := frontendBackendURL(&external); err != nil || got != "https://api.example.com" {
		t.Fatalf("external endpoint required a managed tunnel: %q %v", got, err)
	}
	external.Config.BackendEndpoint.EndpointURL = "https://127.0.0.1"
	if _, err := frontendBackendURL(&external); err == nil {
		t.Fatal("private external URL accepted")
	}
}
