package projects

import (
	"math"
	"testing"

	"localcloud/engine/process"
)

func validProjectConfig() ProjectConfig {
	return ProjectConfig{
		Run: process.RunConfig{
			ProjectPath: "/valid/path",
			Runtime:     "node",
			ScriptName:  "dev",
			Port:        3000,
			MemoryMB:    512,
			CPUCores:    1.5,
		},
		Health:     DefaultHealthConfig(),
		Publishing: DefaultPublishingConfig(),
	}
}

func TestProjectConfigValidation(t *testing.T) {
	// 1. Valid config
	cfg := validProjectConfig()
	if err := cfg.NormalizeAndValidate(); err != nil {
		t.Fatalf("expected valid config to pass, got: %v", err)
	}

	// 2. Invalid port
	cfg = validProjectConfig()
	cfg.Run.Port = 80
	if err := cfg.NormalizeAndValidate(); err == nil {
		t.Error("expected error for privileged port 80, got nil")
	}

	// 3. Invalid memory
	cfg = validProjectConfig()
	cfg.Run.MemoryMB = -100
	if err := cfg.NormalizeAndValidate(); err == nil {
		t.Error("expected error for negative memory, got nil")
	}
	cfg.Run.MemoryMB = 2000000 // > 1TB
	if err := cfg.NormalizeAndValidate(); err == nil {
		t.Error("expected error for excessive memory, got nil")
	}

	// 4. Invalid CPU cores (NaN, Inf, negative, excessive)
	cfg = validProjectConfig()
	cfg.Run.CPUCores = math.NaN()
	if err := cfg.NormalizeAndValidate(); err == nil {
		t.Error("expected error for NaN cpuCores, got nil")
	}
	cfg.Run.CPUCores = math.Inf(1)
	if err := cfg.NormalizeAndValidate(); err == nil {
		t.Error("expected error for Inf cpuCores, got nil")
	}
	cfg.Run.CPUCores = 0
	if err := cfg.NormalizeAndValidate(); err == nil {
		t.Error("expected error for 0 cpuCores, got nil")
	}

	// 5. Invalid runtime
	cfg = validProjectConfig()
	cfg.Run.Runtime = "ruby"
	if err := cfg.NormalizeAndValidate(); err == nil {
		t.Error("expected error for unsupported runtime 'ruby', got nil")
	}

	// 6. Invalid script
	cfg = validProjectConfig()
	cfg.Run.ScriptName = ""
	if err := cfg.NormalizeAndValidate(); err == nil {
		t.Error("expected error for empty script name, got nil")
	}
}

func TestHealthConfigValidation(t *testing.T) {
	h := DefaultHealthConfig()
	if err := h.NormalizeAndValidate(); err != nil {
		t.Fatalf("expected default health config to be valid, got: %v", err)
	}

	// Scheme/host not allowed
	h.Path = "http://localhost:3000/health"
	if err := h.NormalizeAndValidate(); err == nil {
		t.Error("expected absolute URL to be rejected, got nil")
	}

	// Normalizes relative path without leading slash
	h.Path = "api/health"
	if err := h.NormalizeAndValidate(); err != nil {
		t.Errorf("expected relative path to be accepted, got: %v", err)
	}
	if h.Path != "/api/health" {
		t.Errorf("expected path to be normalized to '/api/health', got %q", h.Path)
	}

	// ExpectedStatus out of range
	h.ExpectedStatus = 99
	if err := h.NormalizeAndValidate(); err == nil {
		t.Error("expected status < 100 to be rejected, got nil")
	}
	h.ExpectedStatus = 600
	if err := h.NormalizeAndValidate(); err == nil {
		t.Error("expected status > 599 to be rejected, got nil")
	}

	// StartupSeconds bounds
	h.ExpectedStatus = 200
	h.StartupSeconds = 2
	if err := h.NormalizeAndValidate(); err == nil {
		t.Error("expected startupSeconds < 5 to be rejected, got nil")
	}
	h.StartupSeconds = 500
	if err := h.NormalizeAndValidate(); err == nil {
		t.Error("expected startupSeconds > 300 to be rejected, got nil")
	}
}

func TestPublishingConfigValidation(t *testing.T) {
	p := DefaultPublishingConfig()
	if err := p.NormalizeAndValidate(); err != nil {
		t.Fatalf("expected default publishing config to be valid, got: %v", err)
	}

	// Temporary mode is valid
	p.Mode = PublishingModeTemporary
	if err := p.NormalizeAndValidate(); err != nil {
		t.Errorf("expected temporary mode to be valid, got: %v", err)
	}

	// Unknown mode
	p.Mode = "invalid-mode"
	if err := p.NormalizeAndValidate(); err == nil {
		t.Error("expected invalid mode to be rejected, got nil")
	}

	// Named mode with valid hostname
	p.Mode = PublishingModeNamed
	p.ConnectionID = "conn_test"
	p.Hostname = "api.mydomain.com"
	if err := p.NormalizeAndValidate(); err != nil {
		t.Errorf("expected valid hostname to be accepted, got: %v", err)
	}

	// Named mode with invalid hostnames
	badHostnames := []string{
		"http://api.mydomain.com",
		"api.mydomain.com/path",
		"*.mydomain.com",
		"user:pass@domain.com",
		"invalid_hostname",
	}
	for _, bad := range badHostnames {
		p.Hostname = bad
		if err := p.NormalizeAndValidate(); err == nil {
			t.Errorf("expected bad hostname %q to be rejected, got nil", bad)
		}
	}
}

func TestFrontendConfigValidation(t *testing.T) {
	f := &FrontendConfig{
		ConnectionID: "conn_123",
		ProjectID:    "prj_abc123",
		Target:       FrontendTargetPreview,
		EnvKey:       "NEXT_PUBLIC_API_URL",
		RequestMode:  FrontendRequestModeBrowser,
	}
	if err := f.NormalizeAndValidate(); err != nil {
		t.Fatalf("expected valid frontend config to pass, got: %v", err)
	}

	// Missing project ID
	f.ProjectID = ""
	if err := f.NormalizeAndValidate(); err == nil {
		t.Error("expected missing projectID to fail, got nil")
	}
	f.ProjectID = "prj_123"

	// Invalid target
	f.Target = "staging"
	if err := f.NormalizeAndValidate(); err == nil {
		t.Error("expected invalid target to fail, got nil")
	}
	f.Target = FrontendTargetProduction

	// Invalid requestMode
	f.RequestMode = "direct"
	if err := f.NormalizeAndValidate(); err == nil {
		t.Error("expected invalid requestMode to fail, got nil")
	}
	f.RequestMode = FrontendRequestModeServer

	// Invalid envKey
	badKeys := []string{"", "123_KEY", "KEY-WITH-DASH", "KEY WITH SPACES"}
	for _, k := range badKeys {
		f.Bindings[0].EnvKey = k
		if err := f.NormalizeAndValidate(); err == nil {
			t.Errorf("expected invalid envKey %q to fail, got nil", k)
		}
	}
}
