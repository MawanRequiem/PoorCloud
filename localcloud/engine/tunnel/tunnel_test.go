package tunnel

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"localcloud/engine/core"
)

// Regression: SettingsPanel persists a cloudflared binary path, but
// findCloudflared only ever checked PATH and the app bin dir, so the
// setting had no effect.
func TestResolveCloudflaredUsesConfiguredPath(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "cloudflared-custom")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}

	got, err := resolveCloudflared(bin)
	if err != nil {
		t.Fatal(err)
	}
	if got != bin {
		t.Fatalf("resolveCloudflared = %q, want configured path %q", got, bin)
	}
}

func TestResolveCloudflaredRejectsMissingConfiguredPath(t *testing.T) {
	if _, err := resolveCloudflared(filepath.Join(t.TempDir(), "does-not-exist")); err == nil {
		t.Fatal("expected error for configured path that does not exist")
	}
}

func TestResolveCloudflaredFallsBackToAppBin(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG_CONFIG_HOME isolation is Linux-specific")
	}
	// Isolate from the host: empty PATH, redirected config dir.
	t.Setenv("PATH", t.TempDir())
	cfgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgDir)

	appBin := filepath.Join(cfgDir, "localcloud", "bin", "cloudflared")
	if err := os.MkdirAll(filepath.Dir(appBin), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appBin, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}

	got, err := resolveCloudflared("")
	if err != nil {
		t.Fatal(err)
	}
	if got != appBin {
		t.Fatalf("resolveCloudflared = %q, want app bin %q", got, appBin)
	}
}

// Characterization test for the URL parser (KB gap: tunnel_test.go).
func TestTunnelURLRegexParsesCloudflaredOutput(t *testing.T) {
	samples := map[string]string{
		"2026-08-20T10:00:00Z INF +----------------------------+ |  Your quick Tunnel has been created! Visit it at (it may take some time to be reachable):  | https://random-words.trycloudflare.com |": "https://random-words.trycloudflare.com",
		"INF https://foo-bar-baz.trycloudflare.com": "https://foo-bar-baz.trycloudflare.com",
		"INF no url here": "",
	}
	for in, want := range samples {
		if got := tunnelURLRegex.FindString(in); got != want {
			t.Errorf("regex on %q = %q, want %q", in, got, want)
		}
	}
}

func TestStartEphemeralTunnelPreflightMissingBinary(t *testing.T) {
	// Isolate from system PATH and storage
	t.Setenv("PATH", t.TempDir())
	cfgDir := t.TempDir()
	core.SetStorageDir(cfgDir)
	defer core.ResetStorageDir()

	err := core.SaveConfig(&core.AppConfig{
		CloudflaredPath: filepath.Join(cfgDir, "nonexistent-cloudflared"),
	})
	if err != nil {
		t.Fatal(err)
	}

	statusCalled := false
	var recordedStatus string
	err = StartEphemeralTunnelWithRunID("proj-preflight", "run-1", context.Background(), 3000, func(status, url string, err error) {
		statusCalled = true
		recordedStatus = status
	})

	if err == nil {
		t.Fatal("expected preflight error for missing cloudflared binary")
	}
	if !statusCalled || recordedStatus != "FAILED" {
		t.Fatalf("expected FAILED status callback, got called=%v status=%s", statusCalled, recordedStatus)
	}
	st, _ := GetTunnelStatusForProject("proj-preflight")
	if st != "FAILED" {
		t.Fatalf("expected stored status FAILED, got %s", st)
	}
	if lastErr := GetTunnelLastError("proj-preflight"); lastErr == "" {
		t.Fatal("expected non-empty last error recorded")
	}
}

func TestStopTunnelForProjectCleansUp(t *testing.T) {
	inst := &TunnelInstance{
		ProjectID: "proj-stop",
		Status:    "CONNECTED",
		URL:       "https://test.trycloudflare.com",
	}
	manager.mu.Lock()
	manager.instances["proj-stop"] = inst
	manager.mu.Unlock()

	StopTunnelForProject("proj-stop")
	st, url := GetTunnelStatusForProject("proj-stop")
	if st != "DISCONNECTED" || url != "" {
		t.Fatalf("expected DISCONNECTED and empty url, got %s, %s", st, url)
	}
}

func TestTunnelReconnectionAttempts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("mock script execution is linux-specific")
	}
	tmpDir := t.TempDir()
	bin := filepath.Join(tmpDir, "cloudflared")
	// script that immediately fails with an error
	script := "#!/bin/sh\nif [ \"$1\" = version ]; then echo \"cloudflared version 2024.8.3\"; exit 0; fi\necho 'mock tunnel connection error' 1>&2\nexit 1\n"
	if err := os.WriteFile(bin, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	core.SetStorageDir(tmpDir)
	defer core.ResetStorageDir()
	_ = core.SaveConfig(&core.AppConfig{
		CloudflaredPath: bin,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()

	var mu sync.Mutex
	statuses := []string{}

	_ = StartEphemeralTunnelWithRunID("proj-reconn", "run-reconn", ctx, 4000, func(status, url string, err error) {
		mu.Lock()
		statuses = append(statuses, status)
		mu.Unlock()
	})

	<-ctx.Done()
	StopTunnelForProject("proj-reconn")

	mu.Lock()
	defer mu.Unlock()
	hasConnecting := false
	for _, s := range statuses {
		if s == "CONNECTING" {
			hasConnecting = true
		}
	}
	if !hasConnecting {
		t.Fatalf("expected CONNECTING in statuses, got %v", statuses)
	}
}
