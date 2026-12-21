package projects

import (
	"context"
	"fmt"
	"strings"
	"time"

	"localcloud/engine/gateway"
	"localcloud/engine/tunnel"
	"localcloud/engine/vercel"
)

// awaitPublicBackendHealth retries only inside the connector's readiness
// context. Each check retains the resolver's pinned HTTPS request bounds.
func awaitPublicBackendHealth(ctx context.Context, check func(context.Context) (PublicBackendHealth, error)) (PublicBackendHealth, error) {
	delay := 250 * time.Millisecond
	for {
		if err := ctx.Err(); err != nil {
			return PublicBackendHealth{}, err
		}
		result, err := check(ctx)
		if ctx.Err() != nil {
			return PublicBackendHealth{}, ctx.Err()
		}
		if err == nil {
			return result, nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return PublicBackendHealth{}, ctx.Err()
		case <-timer.C:
		}
		if delay < 2*time.Second {
			delay *= 2
		}
	}
}

// The caller holds registry.mu. Revocation leaves local routes and artifacts
// alive. The connector lifecycle owner cancels its own context separately.
func revokePublicationEndpointLocked(p *Project) {
	if p.gateway != nil {
		p.gateway.RevokePublicURL(p.PublicationGeneration)
	}
	if p.TunnelURL != "" || p.PublicHealth.Status == "healthy" {
		p.EndpointGeneration++
	}
	p.TunnelURL, p.BackendEndpointURL = "", ""
	p.PublicHealth = PublicBackendHealth{Status: "unknown"}
}

func invalidateBackendPublicHealthLocked(p *Project) {
	if p.PublicHealth.Status == "healthy" {
		p.EndpointGeneration++
	}
	p.PublicHealth = PublicBackendHealth{Status: "unknown"}
	p.BackendEndpointURL = ""
}

func setPublicationEndpointLocked(p *Project, publicURL string) error {
	if err := vercel.ValidateBackendURL(publicURL); err != nil {
		return err
	}
	origin, err := gateway.NormalizeOrigin(publicURL)
	if err != nil {
		return fmt.Errorf("publication requires an exact HTTPS origin: %w", err)
	}
	if p.PublicationGeneration == 0 {
		p.PublicationGeneration = 1
	}
	if p.gateway != nil && p.publishPort == p.gatewayPort {
		scope := gateway.PublicScope(p.Config.Publishing.Target)
		if scope == "" {
			scope = gateway.PublicScopeSite
		}
		if err := p.gateway.SetPublicURLForGeneration(gateway.PublicURLConfig{URL: origin, Scope: scope, Generation: p.PublicationGeneration}); err != nil {
			return err
		}
	}
	if p.TunnelURL != origin {
		p.EndpointGeneration++
		p.PublicHealth = PublicBackendHealth{Status: "unknown"}
		p.BackendEndpointURL = ""
	}
	p.TunnelURL = origin
	return nil
}

// CheckPublicBackend probes only the configured health path on the captured
// public endpoint. Provider credentials/transports are never used. A late
// result cannot verify a replacement endpoint, application or configuration.
func CheckPublicBackend(ctx context.Context, projectID string, expectedRevision int64) (PublicBackendHealth, error) {
	return checkPublicBackend(ctx, projectID, expectedRevision, publicBackendProbeIO{})
}

func checkPublicBackend(ctx context.Context, projectID string, expectedRevision int64, network publicBackendProbeIO) (PublicBackendHealth, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	p, err := SnapshotProject(projectID)
	if err != nil {
		return PublicBackendHealth{}, err
	}
	if expectedRevision != 0 && expectedRevision != p.ConfigRevision {
		return PublicBackendHealth{}, fmt.Errorf("settings changed; reload before checking the backend")
	}
	runtime := *p.endpointSnapshot
	external := p.Config.BackendEndpoint != nil && p.Config.BackendEndpoint.Mode == EndpointModeExternal
	base := p.TunnelURL
	if external {
		base = strings.TrimRight(p.Config.BackendEndpoint.EndpointURL, "/")
	} else if base == "" || runtime.localHealth != "healthy" {
		return PublicBackendHealth{}, fmt.Errorf("start a healthy backend and publish its API before checking public health")
	}
	// Used to map the health route only. The public result is committed after
	// the pinned HTTPS request succeeds and its captured owner is rechecked.
	runtime.verifiedURL = base
	decision, err := resolveEndpoints(p.Config, runtime)
	if err != nil {
		return PublicBackendHealth{}, err
	}
	health, err := publicBackendHealthConfig(p.Config, decision)
	if err != nil {
		return PublicBackendHealth{}, err
	}
	result, probeErr := probePublicBackend(ctx, base, health, network)
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return PublicBackendHealth{}, err
	}
	current := registry.projects[projectID]
	if current == nil || current.RunID != p.RunID || current.ConfigRevision != p.ConfigRevision || current.EndpointGeneration != p.EndpointGeneration || current.PublicationGeneration != p.PublicationGeneration {
		return PublicBackendHealth{}, fmt.Errorf("backend endpoint changed during its health check; check the current endpoint")
	}
	currentRuntime := captureEndpointRuntime(current)
	if !external && (current.TunnelURL != base || currentRuntime.localHealth != "healthy" || currentRuntime.backendRunID != runtime.backendRunID) {
		return PublicBackendHealth{}, fmt.Errorf("backend stopped during its public health check")
	}
	if current.PublicHealth.Status == "healthy" && probeErr != nil {
		current.EndpointGeneration++
	}
	current.PublicHealth = result
	current.BackendEndpointURL = PublicBackendURL(current)
	current.Revision++
	return result, probeErr
}

// LegacyStartApplicationAndPublish preserves the old combined action while
// StartApplication and its operation API always perform local work only.
func LegacyStartApplicationAndPublish(projectID string, cb ApplicationCallbacks) error {
	if err := startApplicationWithPublication(projectID, 0, cb, nil, true); err != nil {
		return err
	}
	p, err := SnapshotProject(projectID)
	if err != nil {
		return err
	}
	if p.Config.Publishing.Mode == PublishingModeOff {
		return nil
	}
	// The public-backend prerequisite sequence already owns its publication.
	if p.publishingCancel != nil {
		return nil
	}
	ready := make(chan struct{}, 1)
	ready <- struct{}{}
	return startApplicationPublishing(projectID, p.RunID, ready, cb)
}

// StopPublishing cancels only its publication context, waits for that exact instance,
// revokes public host/public endpoint state, and leaves application services/gateway-local
// access untouched (R06-08).
func StopPublishing(projectID string) error {
	registry.mu.Lock()
	p := registry.projects[projectID]
	if p == nil {
		registry.mu.Unlock()
		return fmt.Errorf("project %s not found", projectID)
	}
	cancel := p.publishingCancel
	generation := p.PublicationGeneration
	p.publishingCancel = nil
	revokePublicationEndpointLocked(p)
	p.TunnelStatus = "DISCONNECTED"
	p.PublishingStatus = "stopped"
	p.PublicationGeneration++
	p.Revision++
	registry.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	tunnel.StopTunnelForGeneration(projectID, generation)
	return nil
}
