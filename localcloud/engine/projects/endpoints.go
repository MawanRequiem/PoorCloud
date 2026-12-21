package projects

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	"localcloud/engine/gateway"
	"localcloud/engine/vercel"
)

// EndpointResolution is the common routing/binding decision. PublicBackendBase
// is empty until the selected public endpoint has passed its own health check.
// LocalHealth describes only the owned backend process, including for external
// endpoints, which never create a local process.
type EndpointResolution struct {
	Mode                  BackendEndpointMode `json:"mode"`
	BrowserBase           string              `json:"browserBase,omitempty"`
	LocalServerBase       string              `json:"localServerBase,omitempty"`
	PublicBackendBase     string              `json:"publicBackendBase,omitempty"`
	APIMount              string              `json:"apiMount,omitempty"`
	StripPrefix           bool                `json:"stripPrefix"`
	BackendServiceID      string              `json:"backendServiceID,omitempty"`
	FrontendServiceID     string              `json:"frontendServiceID,omitempty"`
	PublicationTarget     PublicationTarget   `json:"publicationTarget"`
	PublishViaGateway     bool                `json:"publishViaGateway"`
	EndpointGeneration    int64               `json:"endpointGeneration"`
	PublicationGeneration int64               `json:"publicationGeneration"`
	ConfigRevision        int64               `json:"configRevision"`
	LocalHealth           string              `json:"localHealth"`
	PublicHealth          PublicBackendHealth `json:"publicHealth"`
}

// Captured under registry.mu. A snapshot never follows a mutable service map
// after the lock is released, or accepts upstream addresses from the WebView.
type endpointRuntime struct {
	verifiedURL           string
	endpointGeneration    int64
	publicationGeneration int64
	configRevision        int64
	backend               *ServiceConfig
	backendRunID          string
	localHealth           string
	publicHealth          PublicBackendHealth
}

func captureEndpointRuntime(p *Project) endpointRuntime {
	runtime := endpointRuntime{endpointGeneration: p.EndpointGeneration, publicationGeneration: p.PublicationGeneration,
		configRevision: p.ConfigRevision, localHealth: "unknown", publicHealth: p.PublicHealth}
	backend := serviceByRole(p.Config.Services, ServiceRoleBackend)
	if backend == nil && p.Config.Publishing.Target == PublicationTargetSite {
		backend = serviceByRole(p.Config.Services, ServiceRoleWeb)
		if backend == nil {
			backend = serviceByRole(p.Config.Services, ServiceRoleFrontend)
		}
	}
	if backend != nil {
		if run := p.serviceRuns[backend.ServiceID]; run != nil {
			owned := run.config
			runtime.backend = &owned
			runtime.backendRunID = run.runID
			if run.ctx != nil && run.ctx.Err() == nil && !run.stopping && run.status == "running" {
				runtime.localHealth = run.health
			}
		}
	} else if len(p.Config.Services) == 0 {
		// The single-service compatibility path predates the service registry.
		runtime.localHealth = p.HealthStatus
	}
	if p.PublicHealth.Status == "healthy" {
		if p.Config.BackendEndpoint != nil && p.Config.BackendEndpoint.Mode == EndpointModeExternal {
			if p.PublicHealth.URL == strings.TrimRight(p.Config.BackendEndpoint.EndpointURL, "/") {
				runtime.verifiedURL = p.PublicHealth.URL
			}
		} else if p.TunnelStatus == "CONNECTED" && p.PublishingStatus == "connected" && runtime.localHealth == "healthy" {
			// PublicHealth.URL records the connector origin, never a stale API
			// base from a previous publication generation.
			if p.PublicHealth.URL == strings.TrimRight(p.TunnelURL, "/") {
				runtime.verifiedURL = p.PublicHealth.URL
			}
		}
	}
	// Preserve the pre-service compatibility representation. Older persisted
	// projects recorded a connected tunnel and URL without a separate
	// PublicHealth record; treat that exact legacy state as the verified origin
	// for the compatibility URL wrapper only.
	if runtime.verifiedURL == "" && len(p.Config.Services) == 0 &&
		p.TunnelStatus == "CONNECTED" && p.PublishingStatus == "connected" &&
		runtime.localHealth == "healthy" && p.TunnelURL != "" {
		runtime.verifiedURL = strings.TrimRight(p.TunnelURL, "/")
	}
	return runtime
}

func resolveProjectEndpoints(p *Project) (EndpointResolution, error) {
	if p == nil {
		return EndpointResolution{}, fmt.Errorf("project not found")
	}
	runtime := p.endpointSnapshot
	if runtime == nil {
		captured := captureEndpointRuntime(p)
		runtime = &captured
	}
	return resolveEndpoints(p.Config, *runtime)
}

// ResolveApplicationEndpoints is read-only: no DNS, health request or provider
// call is needed to display local state or compile local bindings.
func ResolveApplicationEndpoints(projectID string) (EndpointResolution, error) {
	p, err := SnapshotProject(projectID)
	if err != nil {
		return EndpointResolution{}, err
	}
	return resolveProjectEndpoints(p)
}

func resolveEndpoints(config ProjectConfig, runtime endpointRuntime) (EndpointResolution, error) {
	config = cloneProjectConfig(config)
	endpoint := DefaultBackendEndpointConfig()
	if config.BackendEndpoint != nil {
		endpoint = *config.BackendEndpoint
	}
	if err := endpoint.NormalizeAndValidate(); err != nil {
		return EndpointResolution{}, err
	}
	backend := serviceByRole(config.Services, ServiceRoleBackend)
	frontend := serviceByRole(config.Services, ServiceRoleFrontend)
	web := serviceByRole(config.Services, ServiceRoleWeb)
	if runtime.backend != nil && backend != nil && runtime.backend.ServiceID == backend.ServiceID {
		backend = runtime.backend
	}
	target := config.Publishing.Target
	if target == "" {
		target = PublicationTargetSite
	}
	result := EndpointResolution{Mode: endpoint.Mode, APIMount: endpoint.APIPrefix, StripPrefix: endpoint.StripPrefix,
		PublicationTarget: target, EndpointGeneration: runtime.endpointGeneration, PublicationGeneration: runtime.publicationGeneration,
		ConfigRevision: runtime.configRevision, LocalHealth: runtime.localHealth, PublicHealth: runtime.publicHealth}
	if result.LocalHealth == "" {
		result.LocalHealth = "unknown"
	}
	if result.PublicHealth.Status == "" {
		result.PublicHealth.Status = "unknown"
	}
	if backend != nil {
		result.BackendServiceID = backend.ServiceID
	}
	if frontend != nil {
		result.FrontendServiceID = frontend.ServiceID
	}
	result.PublishViaGateway = backend != nil && (endpoint.GatewayMode == GatewayModeGateway || target == PublicationTargetSite && frontend != nil)
	if backend != nil && (frontend != nil || result.PublishViaGateway) {
		if err := validateGatewayService(*backend); err != nil {
			return EndpointResolution{}, err
		}
		if frontend != nil {
			if err := validateGatewayService(*frontend); err != nil {
				return EndpointResolution{}, err
			}
		}
	}
	if endpoint.Mode == EndpointModeExternal {
		if backend != nil {
			return EndpointResolution{}, fmt.Errorf("remove the managed backend before selecting an external backend")
		}
		base := strings.TrimRight(endpoint.EndpointURL, "/")
		if frontend != nil {
			result.BrowserBase, result.LocalServerBase = base, base
		}
		if runtime.verifiedURL == base {
			result.PublicBackendBase = base
		}
		return result, nil
	}
	// A standalone web service has no invented split-application binding.
	// A migrated single-service project can explicitly link its public origin to Vercel.
	linkedWeb := web != nil && config.Frontend != nil && config.BackendEndpoint == nil
	if backend == nil && len(config.Services) != 0 && !linkedWeb {
		return result, nil
	}
	if runtime.verifiedURL != "" {
		if err := vercel.ValidateBackendURL(runtime.verifiedURL); err != nil {
			return EndpointResolution{}, err
		}
		base, _ := url.Parse(runtime.verifiedURL)
		if base.Path != "" && base.Path != "/" {
			return EndpointResolution{}, fmt.Errorf("publication URL must identify its HTTPS origin")
		}
		result.PublicBackendBase = strings.TrimRight(runtime.verifiedURL, "/")
		if result.PublishViaGateway {
			result.PublicBackendBase += endpoint.APIPrefix
		} else {
			result.PublicBackendBase += endpoint.BasePath
		}
	}
	if backend != nil && frontend != nil {
		serverPath := endpoint.BasePath
		if endpoint.Mode == EndpointModeLocal || target == PublicationTargetSite || result.PublishViaGateway {
			if !endpoint.StripPrefix {
				serverPath = endpoint.APIPrefix
			} else {
				serverPath = ""
			}
		}
		result.LocalServerBase = serviceURL(*backend) + serverPath
		if endpoint.Mode == EndpointModeTunnel && target == PublicationTargetAPI {
			result.BrowserBase = result.PublicBackendBase
		} else {
			result.BrowserBase = endpoint.APIPrefix
		}
	}
	return result, nil
}

func validateGatewayService(service ServiceConfig) error {
	address := strings.Trim(service.BindAddress, "[]")
	if address == "" {
		address = "127.0.0.1"
	}
	ip := net.ParseIP(address)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("service %s must bind a loopback address before starting the application gateway", service.ServiceID)
	}
	return nil
}

// ServiceBindings keeps the local and Vercel destination key lists separate.
// Direct static builds use the Vercel list because their bytes run remotely.
func (r EndpointResolution) ServiceBindings(config ProjectConfig, forVercel bool) (ServiceEndpointResolution, error) {
	return r.serviceBindings(config, forVercel, true)
}

// serviceBindings is shared by strict execution paths and the local journal
// reservation path. When requireVerified is false, it may describe an
// unresolved public binding but never authorizes a provider/build action.
func (r EndpointResolution) serviceBindings(config ProjectConfig, forVercel, requireVerified bool) (ServiceEndpointResolution, error) {
	result := ServiceEndpointResolution{BrowserURL: r.BrowserBase, ServerURL: r.LocalServerBase,
		APIMount: r.APIMount, StripPrefix: r.StripPrefix, PublicationTarget: r.PublicationTarget,
		BackendServiceID: r.BackendServiceID, FrontendServiceID: r.FrontendServiceID}
	if forVercel || r.Mode == EndpointModeTunnel && r.PublicationTarget == PublicationTargetAPI {
		result.EndpointGeneration, result.PublicationGeneration = r.EndpointGeneration, r.PublicationGeneration
	}
	if forVercel {
		if requireVerified && r.Mode == EndpointModeLocal && config.BackendEndpoint != nil {
			return result, fmt.Errorf("a Vercel frontend cannot use a local-only backend; select a public tunnel or external HTTPS endpoint")
		}
		if requireVerified && r.PublicBackendBase == "" {
			return result, fmt.Errorf("select a public backend and verify its health before building or deploying to Vercel")
		}
		result.BrowserURL, result.ServerURL = r.PublicBackendBase, r.PublicBackendBase
		if !requireVerified && result.BrowserURL == "" && config.BackendEndpoint != nil && config.BackendEndpoint.Mode == EndpointModeExternal {
			base := strings.TrimRight(config.BackendEndpoint.EndpointURL, "/")
			result.BrowserURL, result.ServerURL = base, base
		}
		if config.Frontend != nil {
			result.Bindings = slices.Clone(config.Frontend.Bindings)
		}
		return result, nil
	}
	if r.FrontendServiceID == "" || r.BackendServiceID == "" && r.Mode != EndpointModeExternal {
		return result, nil
	}
	if r.Mode == EndpointModeTunnel && r.PublicationTarget == PublicationTargetAPI && r.PublicBackendBase == "" {
		return result, fmt.Errorf("publish the API and wait for public health before starting or building this frontend")
	}
	if config.BackendEndpoint != nil {
		result.Bindings = slices.Clone(config.BackendEndpoint.Bindings)
	}
	if len(result.Bindings) == 0 {
		key := "VITE_API_URL"
		if config.BackendEndpoint != nil && config.BackendEndpoint.EndpointEnvKey != "" {
			key = config.BackendEndpoint.EndpointEnvKey
		}
		result.Bindings = []EndpointBinding{{Consumer: EndpointConsumerBrowser, EnvKey: key}}
	}
	return result, nil
}

func FrontendBackendURL(p *Project) (string, error) {
	r, err := resolveProjectEndpoints(p)
	if err != nil {
		return "", err
	}
	// The compatibility adapter historically returned an explicitly configured
	// external base. New deployment/build paths still call ServiceBindings with
	// strict public-health validation after their dedicated probe.
	if r.Mode == EndpointModeExternal {
		values, err := r.serviceBindings(p.Config, true, false)
		return values.BrowserURL, err
	}
	values, err := r.ServiceBindings(p.Config, true)
	return values.BrowserURL, err
}

func PublicBackendURL(p *Project) string {
	r, err := resolveProjectEndpoints(p)
	if err != nil {
		return ""
	}
	return r.PublicBackendBase
}

// Public health paths are origin-relative. In preserve mode a backend health
// path outside the mount must be changed explicitly, never checked on the FE.
func publicBackendHealthConfig(config ProjectConfig, resolution EndpointResolution) (HealthConfig, error) {
	health := config.Health
	if backend := serviceByRole(config.Services, ServiceRoleBackend); backend != nil {
		health = backend.Health
	} else if config.Publishing.Target == PublicationTargetSite {
		if web := serviceByRole(config.Services, ServiceRoleWeb); web != nil {
			health = web.Health
		} else if frontend := serviceByRole(config.Services, ServiceRoleFrontend); frontend != nil {
			health = frontend.Health
		}
	}
	if err := health.NormalizeAndValidate(); err != nil {
		return health, err
	}
	if resolution.Mode != EndpointModeExternal && resolution.PublishViaGateway {
		if resolution.StripPrefix {
			health.Path = resolution.APIMount + health.Path
		} else if !apiPathMatches(health.Path, resolution.APIMount) {
			return health, fmt.Errorf("select a backend health path within %s before publishing this API", resolution.APIMount)
		}
	}
	return health, nil
}

func apiPathMatches(value, prefix string) bool {
	return value == prefix || strings.HasPrefix(value, prefix+"/")
}

// Compatibility wrapper for callers that already own the selected ports. All
// URL validation and publication routing still run through resolveEndpoints.
type BackendEndpointResolution struct {
	Mode       BackendEndpointMode `json:"mode"`
	URL        string              `json:"url"`
	Local      bool                `json:"local"`
	Public     bool                `json:"public"`
	ViaGateway bool                `json:"viaGateway"`
}

func ResolveBackendEndpoint(cfg *BackendEndpointConfig, backendPort, gatewayPort int, verifiedURL string) (BackendEndpointResolution, error) {
	config := ProjectConfig{BackendEndpoint: cfg, Publishing: PublishingConfig{Target: PublicationTargetAPI}}
	if cfg == nil || cfg.Mode != EndpointModeExternal {
		if backendPort <= 1024 || backendPort > 65535 {
			return BackendEndpointResolution{}, fmt.Errorf("invalid backend port %d", backendPort)
		}
		config.Services = []ServiceConfig{{ServiceID: "backend", Role: ServiceRoleBackend, Port: backendPort, BindAddress: "127.0.0.1"}}
	} else {
		verifiedURL = strings.TrimRight(cfg.EndpointURL, "/")
	}
	r, err := resolveEndpoints(config, endpointRuntime{verifiedURL: verifiedURL})
	if err != nil {
		return BackendEndpointResolution{}, err
	}
	result := BackendEndpointResolution{Mode: r.Mode, ViaGateway: r.PublishViaGateway}
	if r.Mode != EndpointModeLocal {
		if r.PublicBackendBase == "" {
			return result, fmt.Errorf("public backend endpoint is not ready")
		}
		result.URL, result.Public = r.PublicBackendBase, true
		return result, nil
	}
	port := backendPort
	if r.PublishViaGateway {
		if gatewayPort <= 1024 || gatewayPort > 65535 {
			return result, fmt.Errorf("gateway endpoint is not ready")
		}
		port = gatewayPort
	}
	result.URL, result.Local = fmt.Sprintf("http://127.0.0.1:%d", port), true
	return result, nil
}

func publishThroughGateway(config ProjectConfig, _ bool) bool {
	r, err := resolveEndpoints(config, endpointRuntime{})
	return err == nil && r.PublishViaGateway
}

func normalizeBackendBasePath(value string) (string, error) {
	if value == "" || value == "/" {
		return "", nil
	}
	return gateway.NormalizeAPIPrefix(value)
}
