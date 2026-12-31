package projects

import (
	"os"
	"path/filepath"
	"testing"

	"localcloud/engine/scanner"
)

func TestServiceURL(t *testing.T) {
	tests := []struct {
		name      string
		address   string
		port      int
		confirmed bool
		want      string
	}{
		{name: "empty address", port: 8080, want: "http://127.0.0.1:8080"},
		{name: "IPv4 loopback", address: "127.0.0.1", port: 8080, want: "http://127.0.0.1:8080"},
		{name: "IPv4 wildcard", address: "0.0.0.0", port: 8080, want: "http://127.0.0.1:8080"},
		{name: "bracketed IPv6 loopback", address: "[::1]", port: 8080, want: "http://[::1]:8080"},
		{name: "noncanonical IPv6 wildcard", address: "[0:0:0:0:0:0:0:0]", port: 8080, want: "http://[::1]:8080"},
		{name: "confirmed nonloopback", address: "192.0.2.10", port: 8080, confirmed: true, want: "http://192.0.2.10:8080"},
		{name: "unconfirmed nonloopback", address: "192.0.2.10", port: 8080},
		{name: "malformed host", address: "not-an-ip", port: 8080},
		{name: "invalid port", address: "127.0.0.1", port: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := serviceURL(ServiceConfig{BindAddress: tt.address, Port: tt.port, PublicBindConfirmed: tt.confirmed})
			if got != tt.want {
				t.Fatalf("serviceURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveBackendEndpointRejectsUnreadyTunnel(t *testing.T) {
	cfg := DefaultBackendEndpointConfig()
	cfg.Mode = EndpointModeTunnel
	if _, err := ResolveBackendEndpoint(&cfg, 8080, 9000, ""); err == nil {
		t.Fatal("expected an unready tunnel to be rejected")
	}
}

func TestResolveBackendEndpointUsesGatewayForLocalFrontend(t *testing.T) {
	cfg := DefaultBackendEndpointConfig()
	cfg.GatewayMode = GatewayModeGateway
	resolved, err := ResolveBackendEndpoint(&cfg, 8080, 9090, "")
	if err != nil {
		t.Fatal(err)
	}
	if resolved.URL != "http://127.0.0.1:9090" || !resolved.Local || !resolved.ViaGateway {
		t.Fatalf("unexpected endpoint: %+v", resolved)
	}
}

func TestResolveBackendEndpointExternalRemainsPublic(t *testing.T) {
	cfg := BackendEndpointConfig{Mode: EndpointModeExternal, EndpointURL: "https://api.example.com/"}
	resolved, err := ResolveBackendEndpoint(&cfg, 8080, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if resolved.URL != "https://api.example.com" || !resolved.Public || resolved.Local {
		t.Fatalf("unexpected endpoint: %+v", resolved)
	}
}

func TestResolveBackendEndpointTunnelRequiresHTTPS(t *testing.T) {
	cfg := BackendEndpointConfig{Mode: EndpointModeTunnel, TunnelMode: TunnelModeTemporary}
	if _, err := ResolveBackendEndpoint(&cfg, 8080, 0, "http://public.example.test"); err == nil {
		t.Fatal("insecure tunnel URL accepted")
	}
}

func TestRegisterApplicationConvertsScannerCandidates(t *testing.T) {
	root := t.TempDir()
	frontendRoot := filepath.Join(root, "frontend")
	backendRoot := filepath.Join(root, "backend")
	if err := os.MkdirAll(frontendRoot, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(backendRoot, 0700); err != nil {
		t.Fatal(err)
	}
	ResetForTesting(t.TempDir())
	id, err := RegisterApplicationWithConfig(&scanner.ApplicationScanResult{
		Name: "sample", RootDir: root,
		Services: []scanner.ServiceCandidate{
			{ServiceID: "frontend", Role: "frontend", RootDir: frontendRoot, Runtime: "node", Port: 3000, DevCommand: &scanner.ServiceCommand{Executable: "node", Args: []string{"server.js"}}},
			{ServiceID: "backend", Role: "backend", RootDir: backendRoot, Runtime: "go", Port: 8080, DevCommand: &scanner.ServiceCommand{Executable: "go", Args: []string{"run", "."}}},
		},
	}, ProjectConfig{BackendEndpoint: func() *BackendEndpointConfig { c := DefaultBackendEndpointConfig(); return &c }()})
	if err != nil {
		t.Fatal(err)
	}
	p, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Config.Services) != 2 || p.Config.Services[0].DevCommand == nil || p.Config.Services[1].DevCommand == nil {
		t.Fatalf("services were not converted: %+v", p.Config.Services)
	}
	_ = RemoveProject(id)
}
