package gateway

import (
	"fmt"
	"net/http"
	"strings"
)

type PublicScope string

const (
	PublicScopeSite PublicScope = "site"
	PublicScopeAPI  PublicScope = "api"
)

// PublicURLConfig is supplied by the publication owner after validating its
// provider identity. Generation belongs to publication, independently of the
// application run. A reconnect may replace the URL within the same generation.
type PublicURLConfig struct {
	URL        string
	Scope      PublicScope
	Generation int64
}

type deploymentOrigin struct {
	operationID string
	origin      string
}

type requestPolicy struct {
	public  bool
	scope   PublicScope
	scheme  string
	origins [2]string
}

type requestPolicyContextKey struct{}

// SetPublicURLForGeneration replaces the exact public host without changing
// listener hosts, routes or upstreams. Scope changes require a new generation.
// Revoked generations cannot be reattached by a late publication callback.
func (g *Gateway) SetPublicURLForGeneration(cfg PublicURLConfig) error {
	origin, err := NormalizeOrigin(cfg.URL)
	if err != nil || !strings.HasPrefix(origin, "https://") {
		return fmt.Errorf("public gateway URL must be an exact HTTPS origin")
	}
	if cfg.Scope != PublicScopeSite && cfg.Scope != PublicScopeAPI {
		return fmt.Errorf("choose website or API publication scope")
	}
	if cfg.Generation <= 0 {
		return fmt.Errorf("publication generation must be positive")
	}
	if cfg.Scope == PublicScopeAPI && g.config.Backend.ServiceID == "" {
		return fmt.Errorf("select a managed backend before publishing the API")
	}
	host := strings.TrimPrefix(origin, "https://")
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.setPublicURLLocked(host, cfg.Scope, cfg.Generation)
}

func (g *Gateway) setPublicURLLocked(host string, scope PublicScope, generation int64) error {
	if g.stopped {
		return fmt.Errorf("start the application before publishing")
	}
	if generation < g.publicGeneration || generation == g.publicGeneration && g.publicRevoked {
		return fmt.Errorf("publication has been replaced or stopped")
	}
	if generation == g.publicGeneration && g.publicScope != scope {
		return fmt.Errorf("stop publishing before changing its scope")
	}
	if _, local := g.localHosts[host]; local {
		return fmt.Errorf("public gateway URL must use a public hostname")
	}
	if generation != g.publicGeneration || host != g.publicHost {
		g.candidateOrigin, g.successfulOrigin = deploymentOrigin{}, deploymentOrigin{}
	}
	g.publicHost, g.publicScheme = host, "https"
	g.publicScope, g.publicGeneration = scope, generation
	g.publicRevoked = false
	return nil
}

// SetPublicURL is the compatibility website-publication wrapper. Lifecycle
// owners use SetPublicURLForGeneration and RevokePublicURL so stale callbacks
// cannot change a newer publication.
func (g *Gateway) SetPublicURL(rawURL string) error {
	var host string
	if rawURL != "" {
		origin, err := NormalizeOrigin(rawURL)
		if err != nil || !strings.HasPrefix(origin, "https://") {
			return fmt.Errorf("public gateway URL must be an exact HTTPS origin")
		}
		host = strings.TrimPrefix(origin, "https://")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if host == "" {
		g.revokePublicURLLocked()
		return nil
	}
	next := g.publicGeneration + 1
	if next <= 0 {
		return fmt.Errorf("publication generation limit reached")
	}
	return g.setPublicURLLocked(host, PublicScopeSite, next)
}

// RevokePublicURL removes only the current publication and its temporary
// origins. The generation is retained to reject callbacks from a stopped run.
func (g *Gateway) RevokePublicURL(generation int64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if generation <= 0 || generation != g.publicGeneration || g.publicRevoked {
		return false
	}
	g.revokePublicURLLocked()
	return true
}

// SuspendPublicURL removes ingress during connector recovery while retaining
// the owning generation and scope. Stop still revokes the generation forever.
func (g *Gateway) SuspendPublicURL(generation int64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if generation <= 0 || generation != g.publicGeneration || g.publicRevoked || g.stopped {
		return false
	}
	g.publicHost, g.publicScheme = "", ""
	g.candidateOrigin, g.successfulOrigin = deploymentOrigin{}, deploymentOrigin{}
	return true
}

func (g *Gateway) revokePublicURLLocked() {
	g.publicHost, g.publicScheme, g.publicScope = "", "", ""
	g.publicRevoked = true
	g.candidateOrigin, g.successfulOrigin = deploymentOrigin{}, deploymentOrigin{}
}

// RegisterDeploymentOrigin admits one exact provider-validated HTTPS origin.
// The deployment owner must first verify explicit registration approval,
// provider ownership, and its current operation/endpoint identity. Only one
// candidate and the previous successful origin can be retained at a time.
func (g *Gateway) RegisterDeploymentOrigin(generation int64, operationID, rawOrigin string) error {
	if operationID == "" || len(operationID) > 128 || strings.ContainsAny(operationID, " \t\r\n\x00") {
		return fmt.Errorf("deployment operation identity is required")
	}
	origin, err := NormalizeOrigin(rawOrigin)
	if err != nil || !strings.HasPrefix(origin, "https://") {
		return fmt.Errorf("deployment origin must be an exact HTTPS origin")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.currentPublicationLocked(generation) {
		return fmt.Errorf("publication has been replaced or stopped")
	}
	for _, existing := range []deploymentOrigin{g.candidateOrigin, g.successfulOrigin} {
		if existing.operationID == operationID {
			if existing.origin != origin {
				return fmt.Errorf("deployment origin changed; prepare deployment again")
			}
			return nil
		}
	}
	if g.candidateOrigin.operationID != "" {
		return fmt.Errorf("another deployment is awaiting completion")
	}
	g.candidateOrigin = deploymentOrigin{operationID: operationID, origin: origin}
	return nil
}

// CompleteDeploymentOrigin promotes the current candidate and retires the
// superseded successful deployment's origin without changing configured CORS.
func (g *Gateway) CompleteDeploymentOrigin(generation int64, operationID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.currentPublicationLocked(generation) || operationID == "" {
		return fmt.Errorf("publication has been replaced or stopped")
	}
	if g.candidateOrigin.operationID == "" && g.successfulOrigin.operationID == operationID {
		return nil
	}
	if g.candidateOrigin.operationID != operationID {
		return fmt.Errorf("deployment operation has been replaced or canceled")
	}
	g.successfulOrigin, g.candidateOrigin = g.candidateOrigin, deploymentOrigin{}
	return nil
}

// RemoveDeploymentOrigin cancels only the matching candidate. Failure/cancel
// must preserve the previous successful deployment and configured origins.
func (g *Gateway) RemoveDeploymentOrigin(generation int64, operationID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.currentPublicationLocked(generation) || operationID == "" || g.candidateOrigin.operationID != operationID {
		return false
	}
	g.candidateOrigin = deploymentOrigin{}
	return true
}

// RetireDeploymentOrigin removes a superseded successful deployment even when
// its replacement did not approve origin registration. It never changes a
// newer successful deployment, the current candidate, or configured origins.
func (g *Gateway) RetireDeploymentOrigin(generation int64, operationID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.currentPublicationLocked(generation) || operationID == "" || g.successfulOrigin.operationID != operationID {
		return false
	}
	g.successfulOrigin = deploymentOrigin{}
	return true
}

func (g *Gateway) currentPublicationLocked(generation int64) bool {
	return !g.stopped && !g.publicRevoked && g.publicHost != "" && generation > 0 && generation == g.publicGeneration
}

// policyForRequest captures host admission, public scope, scheme and temporary
// CORS origins under one lock. A concurrent publication replacement cannot turn
// an admitted API-only request into a local frontend request.
func (g *Gateway) policyForRequest(r *http.Request) (requestPolicy, bool) {
	host, err := normalizeHost(r.Host)
	if err != nil {
		return requestPolicy{}, false
	}
	policy := requestPolicy{scheme: "http"}
	if r.TLS != nil {
		policy.scheme = "https"
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.stopped {
		return requestPolicy{}, false
	}
	_, configured := g.allowedHosts[host]
	_, local := g.localHosts[host]
	policy.public = g.publicHost != "" && host == g.publicHost
	if policy.public {
		policy.scope, policy.scheme = g.publicScope, g.publicScheme
	}
	policy.origins = [2]string{g.candidateOrigin.origin, g.successfulOrigin.origin}
	return policy, configured || local || policy.public
}

// NormalizeAPIPrefix is shared by configuration and request routing. An empty
// selection uses /api; one trailing slash is normalized, ambiguous paths fail.
func NormalizeAPIPrefix(value string) (string, error) {
	for _, ch := range value {
		if ch < 0x20 || ch == 0x7f {
			return "", fmt.Errorf("API prefix contains invalid characters")
		}
	}
	prefix := strings.TrimSpace(value)
	if prefix == "" {
		prefix = "/api"
	}
	if !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	if !validPath(prefix) || strings.ContainsAny(prefix, "%?# ") {
		return "", fmt.Errorf("API prefix must be an absolute path without escapes or dot segments")
	}
	prefix = strings.TrimSuffix(prefix, "/")
	if prefix == "" {
		return "", fmt.Errorf("API prefix must not be the root path")
	}
	return prefix, nil
}

// NormalizeOrigin accepts only an exact HTTP(S) origin, with no wildcard,
// credentials, path, query or fragment. Default ports share one canonical form.
func NormalizeOrigin(value string) (string, error) {
	u, err := parseOrigin(value)
	if err != nil {
		return "", err
	}
	if u.Scheme == "https" && u.Port() == "443" || u.Scheme == "http" && u.Port() == "80" {
		u.Host = u.Hostname()
		if strings.Contains(u.Host, ":") {
			u.Host = "[" + u.Host + "]"
		}
	}
	return u.String(), nil
}
