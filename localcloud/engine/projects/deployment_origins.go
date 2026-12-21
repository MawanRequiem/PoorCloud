package projects

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"

	"localcloud/engine/gateway"
)

// DeploymentOriginRecord retains only the previous successful deployment's
// exact origin and authorization. It is not an additional deployment history.
type DeploymentOriginRecord struct {
	OperationID                string `json:"operationID"`
	ConfigRevision             int64  `json:"configRevision"`
	PublicationGeneration      int64  `json:"publicationGeneration"`
	EndpointGeneration         int64  `json:"endpointGeneration"`
	ProjectID                  string `json:"projectID"`
	TeamID                     string `json:"teamID,omitempty"`
	DeploymentID               string `json:"deploymentID"`
	Origin                     string `json:"origin"`
	OriginRegistrationApproved bool   `json:"originRegistrationApproved"`
}

// ProviderDeploymentIdentity comes from an authenticated, selected-provider
// response. No Wails method accepts this type or a caller-selected origin.
type ProviderDeploymentIdentity struct {
	ProjectID    string
	TeamID       string
	DeploymentID string
	URL          string
}

// VerifiedDeploymentOrigin is an ephemeral engine capability. Its fields are
// private so persisted JSON or a WebView DTO cannot manufacture validation.
// Recovery requires a fresh provider identity and a fresh capability.
type VerifiedDeploymentOrigin struct {
	ctx                   context.Context
	owner                 *Project
	gateway               *gateway.Gateway
	projectID             string
	operationID           string
	configRevision        int64
	publicationGeneration int64
	endpointGeneration    int64
	provider              ProviderDeploymentIdentity
	origin                string
	previous              bool
	consumed              *atomic.Bool
}

type DeploymentOriginState struct {
	Origin     string `json:"origin"`
	Registered bool   `json:"registered"`
	Message    string `json:"message,omitempty"`
}

// SetFrontendDeploymentOriginApproval records the preparation's explicit
// decision before the provider returns a deployment. The caller already owns
// deployment admission; this helper never starts an operation or provider call.
func SetFrontendDeploymentOriginApproval(id, operationID string, expectedRevision, publicationGeneration int64, approved bool) error {
	registry.persistMu.Lock()
	defer registry.persistMu.Unlock()
	registry.mu.RLock()
	p := registry.projects[id]
	if err := checkFrontendOriginOperation(p, operationID, expectedRevision, publicationGeneration); err != nil {
		registry.mu.RUnlock()
		return err
	}
	if p.Deployment.DeploymentID != "" || p.Deployment.URL != "" || p.Deployment.DeploymentOrigin != "" {
		registry.mu.RUnlock()
		return fmt.Errorf("origin registration must be approved in deployment preparation")
	}
	if approved && !frontendOriginManagedByGateway(p) {
		registry.mu.RUnlock()
		return fmt.Errorf("configure the exact deployment origin in the backend's CORS settings")
	}
	candidate := cloneProject(p)
	registry.mu.RUnlock()
	candidate.Deployment.OriginRegistrationApproved = approved
	if err := registry.persistCandidate(id, &candidate); err != nil {
		return err
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.projects[id] != p {
		return fmt.Errorf("deployment operation superseded")
	}
	if err := checkFrontendOriginOperation(p, operationID, expectedRevision, publicationGeneration); err != nil {
		return err
	}
	p.Deployment = candidate.Deployment
	return nil
}

// VerifyFrontendDeploymentOrigin validates the selected project/team and exact
// journaled deployment against a fresh provider response. To restore both
// retained origins, verify/register the previous success first, then the current
// candidate. Neither journal approval nor a saved URL substitutes for this read.
func VerifyFrontendDeploymentOrigin(ctx context.Context, id, operationID string, expectedRevision, publicationGeneration int64, provider ProviderDeploymentIdentity) (VerifiedDeploymentOrigin, error) {
	if ctx == nil {
		return VerifiedDeploymentOrigin{}, fmt.Errorf("deployment verification context is required")
	}
	if err := ctx.Err(); err != nil {
		return VerifiedDeploymentOrigin{}, err
	}
	origin, err := deploymentOrigin(provider.URL)
	if err != nil {
		return VerifiedDeploymentOrigin{}, err
	}
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	p := registry.projects[id]
	if err := checkFrontendOriginOperation(p, operationID, expectedRevision, publicationGeneration); err != nil {
		return VerifiedDeploymentOrigin{}, err
	}
	verified := VerifiedDeploymentOrigin{ctx: ctx, owner: p, gateway: p.gateway, projectID: id,
		operationID: operationID, configRevision: expectedRevision, publicationGeneration: publicationGeneration,
		endpointGeneration: p.EndpointGeneration, provider: provider, origin: origin, consumed: &atomic.Bool{}}
	if previous := p.Deployment.PreviousSuccessfulOrigin; previous != nil && provider.DeploymentID == previous.DeploymentID && provider.DeploymentID != p.Deployment.DeploymentID {
		verified.previous = true
	}
	if _, err := verified.matchRecord(p); err != nil {
		return VerifiedDeploymentOrigin{}, err
	}
	return verified, nil
}

// RegisterVerifiedFrontendDeploymentOrigin writes the exact origin before
// attaching it to the captured gateway/publication. It never changes a route,
// upstream, configured origin list, or project/config revision.
func RegisterVerifiedFrontendDeploymentOrigin(verified VerifiedDeploymentOrigin) (DeploymentOriginState, error) {
	result := DeploymentOriginState{Origin: verified.origin}
	if verified.ctx == nil || verified.origin == "" || verified.consumed == nil || verified.consumed.Swap(true) {
		return result, fmt.Errorf("verify the selected provider deployment before registering its origin")
	}
	if err := verified.ctx.Err(); err != nil {
		return result, err
	}
	registry.persistMu.Lock()
	defer registry.persistMu.Unlock()
	registry.mu.RLock()
	p := registry.projects[verified.projectID]
	if _, err := verified.matchRecord(p); err != nil {
		registry.mu.RUnlock()
		return result, err
	}
	candidate := cloneProject(p)
	if !verified.previous {
		candidate.Deployment.DeploymentOrigin = verified.origin
	}
	registry.mu.RUnlock()
	if err := registry.persistCandidate(verified.projectID, &candidate); err != nil {
		return result, err
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if err := verified.ctx.Err(); err != nil {
		return result, err
	}
	p = registry.projects[verified.projectID]
	record, err := verified.matchRecord(p)
	if err != nil {
		return result, err
	}
	p.Deployment = candidate.Deployment
	if !frontendOriginManagedByGateway(p) {
		result.Message = "Allow " + verified.origin + " in the backend's CORS settings."
		return result, nil
	}
	if !record.OriginRegistrationApproved {
		result.Message = "Approve registration of " + verified.origin + " in deployment preparation, or add this exact origin to the backend's CORS settings."
		return result, nil
	}
	if err := p.gateway.RegisterDeploymentOrigin(verified.publicationGeneration, record.OperationID, verified.origin); err != nil {
		return result, err
	}
	if verified.previous || frontendDeploymentSucceeded(p.Deployment.Status) {
		if err := p.gateway.CompleteDeploymentOrigin(verified.publicationGeneration, record.OperationID); err != nil {
			return result, err
		}
	}
	result.Registered = true
	return result, nil
}

func checkFrontendOriginOperation(p *Project, operationID string, expectedRevision, publicationGeneration int64) error {
	if p == nil || p.Config.Frontend == nil || p.Deployment == nil || operationID == "" || p.Deployment.OperationID != operationID || p.ConfigRevision != expectedRevision || p.Deployment.ConfigRevision != expectedRevision {
		return fmt.Errorf("deployment operation superseded")
	}
	if publicationGeneration <= 0 || p.PublicationGeneration != publicationGeneration || p.Deployment.PublicationGeneration != publicationGeneration || p.Deployment.EndpointGeneration != p.EndpointGeneration {
		return fmt.Errorf("publication changed; prepare the frontend deployment again")
	}
	if p.Deployment.ProjectID != p.Config.Frontend.ProjectID || p.Deployment.TeamID != p.Config.Frontend.TeamID {
		return fmt.Errorf("selected provider project changed; prepare the frontend deployment again")
	}
	return nil
}

func (verified VerifiedDeploymentOrigin) matchRecord(p *Project) (DeploymentOriginRecord, error) {
	if p == nil || p != verified.owner || p.gateway != verified.gateway || p.EndpointGeneration != verified.endpointGeneration {
		return DeploymentOriginRecord{}, fmt.Errorf("deployment origin registration superseded")
	}
	if err := checkFrontendOriginOperation(p, verified.operationID, verified.configRevision, verified.publicationGeneration); err != nil {
		return DeploymentOriginRecord{}, err
	}
	if verified.provider.ProjectID == "" || verified.provider.ProjectID != p.Config.Frontend.ProjectID || verified.provider.TeamID != p.Config.Frontend.TeamID || verified.provider.DeploymentID == "" {
		return DeploymentOriginRecord{}, fmt.Errorf("provider deployment does not belong to the selected project and team")
	}
	d := p.Deployment
	if verified.previous {
		previous := d.PreviousSuccessfulOrigin
		if previous == nil || previous.ProjectID != verified.provider.ProjectID || previous.TeamID != verified.provider.TeamID || previous.DeploymentID != verified.provider.DeploymentID || previous.Origin != verified.origin || previous.ConfigRevision != p.ConfigRevision || previous.PublicationGeneration != p.PublicationGeneration || previous.EndpointGeneration != p.EndpointGeneration {
			return DeploymentOriginRecord{}, fmt.Errorf("previous deployment origin no longer matches its journal")
		}
		return *previous, nil
	}
	if d.Status == "failed" || d.Status == "canceled" {
		return DeploymentOriginRecord{}, fmt.Errorf("deployment has ended; its origin cannot be registered")
	}
	journalOrigin, err := deploymentOrigin(d.URL)
	if err != nil || d.DeploymentID != verified.provider.DeploymentID || journalOrigin != verified.origin || d.DeploymentOrigin != "" && d.DeploymentOrigin != verified.origin {
		return DeploymentOriginRecord{}, fmt.Errorf("provider deployment identity or URL does not match its journal")
	}
	return frontendDeploymentOriginRecord(d), nil
}

func frontendOriginManagedByGateway(p *Project) bool {
	if p.gateway == nil || p.Config.Frontend == nil {
		return false
	}
	if _, browser := p.Config.Frontend.BindingFor(EndpointConsumerBrowser); !browser {
		return false
	}
	return publishThroughGateway(p.Config, false)
}

// The caller holds registry.mu after the replacement link was persisted, but
// before replacing its journal. Revoke only origins owned by that journal;
// configured CORS and the site's current publication stay available.
func revokeFrontendDeploymentOriginsLocked(p *Project) {
	if p.gateway == nil || p.Deployment == nil {
		return
	}
	d := p.Deployment
	p.gateway.RemoveDeploymentOrigin(d.PublicationGeneration, d.OperationID)
	p.gateway.RetireDeploymentOrigin(d.PublicationGeneration, d.OperationID)
	if previous := d.PreviousSuccessfulOrigin; previous != nil {
		p.gateway.RemoveDeploymentOrigin(previous.PublicationGeneration, previous.OperationID)
		p.gateway.RetireDeploymentOrigin(previous.PublicationGeneration, previous.OperationID)
	}
}

func frontendDeploymentSucceeded(status string) bool {
	return status == "deployed" || status == "succeeded"
}

func frontendDeploymentOriginRecord(d *FrontendDeployment) DeploymentOriginRecord {
	return DeploymentOriginRecord{OperationID: d.OperationID, ConfigRevision: d.ConfigRevision,
		PublicationGeneration: d.PublicationGeneration, EndpointGeneration: d.EndpointGeneration,
		ProjectID: d.ProjectID, TeamID: d.TeamID, DeploymentID: d.DeploymentID,
		Origin: d.DeploymentOrigin, OriginRegistrationApproved: d.OriginRegistrationApproved}
}

func previousSuccessfulDeploymentOrigin(d *FrontendDeployment) *DeploymentOriginRecord {
	if d == nil {
		return nil
	}
	if frontendDeploymentSucceeded(d.Status) && d.DeploymentOrigin != "" {
		previous := frontendDeploymentOriginRecord(d)
		return &previous
	}
	if d.PreviousSuccessfulOrigin != nil {
		previous := *d.PreviousSuccessfulOrigin
		return &previous
	}
	return nil
}

// syncFrontendDeploymentOriginLocked runs only after the terminal journal write
// commits. The registry lock protects its owner check through gateway mutation;
// gateway methods never call the project registry while holding their mutex.
func syncFrontendDeploymentOriginLocked(p *Project, previous *DeploymentOriginRecord) error {
	d := p.Deployment
	if d == nil || !frontendOriginManagedByGateway(p) || d.PublicationGeneration != p.PublicationGeneration || d.EndpointGeneration != p.EndpointGeneration {
		return nil
	}
	switch d.Status {
	case "deployed", "succeeded":
		if d.OriginRegistrationApproved && d.DeploymentOrigin != "" {
			return p.gateway.CompleteDeploymentOrigin(d.PublicationGeneration, d.OperationID)
		}
		if previous != nil && previous.PublicationGeneration == p.PublicationGeneration {
			p.gateway.RetireDeploymentOrigin(previous.PublicationGeneration, previous.OperationID)
		}
	case "failed", "canceled":
		p.gateway.RemoveDeploymentOrigin(d.PublicationGeneration, d.OperationID)
	}
	return nil
}

// RemoveFrontendDeploymentOrigin ends local candidate admission without
// claiming a remotely ambiguous creation was canceled. Its retained journal
// still requires fresh provider validation before any later reconstruction.
func RemoveFrontendDeploymentOrigin(id, operationID string, publicationGeneration int64) bool {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	p := registry.projects[id]
	if p == nil || p.Deployment == nil || p.Deployment.OperationID != operationID || p.Deployment.PublicationGeneration != publicationGeneration || p.PublicationGeneration != publicationGeneration || p.gateway == nil {
		return false
	}
	return p.gateway.RemoveDeploymentOrigin(publicationGeneration, operationID)
}

// Vercel's deployment URL is a provider-assigned hostname, not a custom alias
// or application path. Normalize only its HTTPS origin; never admit a suffix as
// a wildcard CORS rule or accept a user-selected public hostname here.
func deploymentOrigin(value string) (string, error) {
	if value == "" || len(value) > 2048 || strings.ContainsAny(value, " \t\r\n\\?#") {
		return "", fmt.Errorf("provider deployment must return an exact HTTPS deployment origin")
	}
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" && u.Path != "/" || u.RawPath != "" || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Port() != "" && u.Port() != "443" {
		return "", fmt.Errorf("provider deployment must return an exact HTTPS deployment origin")
	}
	host := strings.ToLower(u.Hostname())
	if len(host) > 253 || !strings.HasSuffix(host, ".vercel.app") {
		return "", fmt.Errorf("provider deployment URL must identify its assigned Vercel deployment hostname")
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("provider deployment hostname is invalid")
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
				return "", fmt.Errorf("provider deployment hostname is invalid")
			}
		}
	}
	return "https://" + host, nil
}
