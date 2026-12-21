package tunnel

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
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
