package projects

import (
	"os"
	"path/filepath"
	"testing"

	"localcloud/engine/scanner"
)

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
