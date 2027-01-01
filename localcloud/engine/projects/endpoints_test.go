package projects

import (
	"testing"
)

func TestR05EndpointMatrix(t *testing.T) {
	backend := ServiceConfig{ServiceID: "backend", Role: ServiceRoleBackend, Port: 8080, BindAddress: "127.0.0.1"}
	frontend := ServiceConfig{ServiceID: "frontend", Role: ServiceRoleFrontend, Port: 3000, BindAddress: "127.0.0.1"}
	web := ServiceConfig{ServiceID: "web", Role: ServiceRoleWeb, Port: 8080, BindAddress: "127.0.0.1"}
	for _, tc := range []struct {
		name                        string
		services                    []ServiceConfig
		endpoint                    *BackendEndpointConfig
		target                      PublicationTarget
		public                      string
		browser, server, publicBase string
		gateway                     bool
	}{
		{name: "frontend without backend", services: []ServiceConfig{frontend}},
		{name: "local pair preserves prefix", services: []ServiceConfig{backend, frontend}, endpoint: &BackendEndpointConfig{Mode: EndpointModeLocal}, browser: "/api", server: "http://127.0.0.1:8080/api", gateway: true},
		{name: "local pair strips prefix", services: []ServiceConfig{backend, frontend}, endpoint: &BackendEndpointConfig{Mode: EndpointModeLocal, StripPrefix: true}, browser: "/api", server: "http://127.0.0.1:8080", gateway: true},
		{name: "external explicit base", services: []ServiceConfig{frontend}, endpoint: &BackendEndpointConfig{Mode: EndpointModeExternal, EndpointURL: "https://api.example.com/v1"}, public: "https://api.example.com/v1", browser: "https://api.example.com/v1", server: "https://api.example.com/v1", publicBase: "https://api.example.com/v1"},
		{name: "public site pair", services: []ServiceConfig{backend, frontend}, endpoint: &BackendEndpointConfig{Mode: EndpointModeLocal, GatewayMode: GatewayModeDirect}, target: PublicationTargetSite, public: "https://site.example.com", browser: "/api", server: "http://127.0.0.1:8080/api", publicBase: "https://site.example.com/api", gateway: true},
		{name: "Vercel direct backend root", services: []ServiceConfig{backend}, endpoint: &BackendEndpointConfig{Mode: EndpointModeTunnel}, target: PublicationTargetAPI, public: "https://api.example.com", publicBase: "https://api.example.com"},
		{name: "Vercel gateway API", services: []ServiceConfig{backend}, endpoint: &BackendEndpointConfig{Mode: EndpointModeTunnel, GatewayMode: GatewayModeGateway}, target: PublicationTargetAPI, public: "https://api.example.com", publicBase: "https://api.example.com/api", gateway: true},
		{name: "local frontend with direct public backend", services: []ServiceConfig{backend, frontend}, endpoint: &BackendEndpointConfig{Mode: EndpointModeTunnel}, target: PublicationTargetAPI, public: "https://api.example.com", browser: "https://api.example.com", server: "http://127.0.0.1:8080", publicBase: "https://api.example.com"},
		{name: "standalone web", services: []ServiceConfig{web}, target: PublicationTargetSite, public: "https://site.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := ProjectConfig{Services: tc.services, BackendEndpoint: tc.endpoint, Publishing: PublishingConfig{Target: tc.target}}
			got, err := resolveEndpoints(cfg, endpointRuntime{verifiedURL: tc.public, endpointGeneration: 7})
			if err != nil {
				t.Fatal(err)
			}
			if got.BrowserBase != tc.browser || got.LocalServerBase != tc.server || got.PublicBackendBase != tc.publicBase || got.PublishViaGateway != tc.gateway || got.EndpointGeneration != 7 {
				t.Fatalf("resolution: %+v", got)
			}
		})
	}
}

func TestR05EndpointDoesNotInventServerBrowserBinding(t *testing.T) {
	cfg := ProjectConfig{Services: []ServiceConfig{{ServiceID: "backend", Role: ServiceRoleBackend, Port: 8080}, {ServiceID: "frontend", Role: ServiceRoleFrontend, Port: 3000}}, BackendEndpoint: &BackendEndpointConfig{Mode: EndpointModeLocal, Bindings: []EndpointBinding{{Consumer: EndpointConsumerServer, EnvKey: "SSR_API"}}}}
	resolution, err := resolveEndpoints(cfg, endpointRuntime{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolution.ServiceBindings(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Bindings) != 1 || got.Bindings[0].Consumer != EndpointConsumerServer || got.ServerURL != "http://127.0.0.1:8080/api" {
		t.Fatalf("bindings: %+v", got)
	}
	if _, err := resolution.ServiceBindings(cfg, true); err == nil {
		t.Fatal("Vercel accepted a local endpoint")
	}
}

func TestR05PublicBoundBuildRequiresVerifiedEndpoint(t *testing.T) {
	cfg := ProjectConfig{Services: []ServiceConfig{{ServiceID: "backend", Role: ServiceRoleBackend, Port: 8080}, {ServiceID: "frontend", Role: ServiceRoleFrontend, Port: 3000}}, BackendEndpoint: &BackendEndpointConfig{Mode: EndpointModeTunnel}, Publishing: PublishingConfig{Target: PublicationTargetAPI}, Frontend: &FrontendConfig{Bindings: []EndpointBinding{{Consumer: EndpointConsumerServer, EnvKey: "REMOTE_API"}}}}
	resolution, err := resolveEndpoints(cfg, endpointRuntime{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolution.ServiceBindings(cfg, false); err == nil {
		t.Fatal("missing public endpoint silently became loopback")
	}
	resolution, err = resolveEndpoints(cfg, endpointRuntime{verifiedURL: "https://api.example.com", endpointGeneration: 3})
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolution.ServiceBindings(cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.ServerURL != "https://api.example.com" || got.BrowserURL != got.ServerURL || len(got.Bindings) != 1 || got.Bindings[0].EnvKey != "REMOTE_API" {
		t.Fatalf("Vercel binding: %+v", got)
	}
}

func TestR05RejectsPublicBindBeforePairStartup(t *testing.T) {
	backend := &ServiceConfig{ServiceID: "backend", Role: ServiceRoleBackend, Port: 8080, BindAddress: "0.0.0.0"}
	frontend := &ServiceConfig{ServiceID: "frontend", Role: ServiceRoleFrontend, Port: 3000, BindAddress: "127.0.0.1"}
	if err := validateApplicationTopology(ProjectConfig{Services: []ServiceConfig{*backend, *frontend}}, backend, frontend); err == nil {
		t.Fatal("gateway pair accepted a public backend bind")
	}
}

func TestR05CompatibilityFrontendUsesCommonTopologyValidation(t *testing.T) {
	p := &Project{Config: ProjectConfig{
		Services:        []ServiceConfig{{ServiceID: "backend", Role: ServiceRoleBackend, Port: 8080}},
		BackendEndpoint: &BackendEndpointConfig{Mode: EndpointModeExternal, EndpointURL: "https://api.example.com/v1"},
	}}
	if _, err := FrontendBackendURL(p); err == nil {
		t.Fatal("compatibility wrapper bypassed the managed/external backend conflict")
	}
}
