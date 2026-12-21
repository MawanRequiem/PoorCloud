package tunnel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"localcloud/engine/core"
	"localcloud/engine/keyring"
)

func TestPublicReadinessRejectsStaleURLAndReconnect(t *testing.T) {
	const id = "readiness-current-attempt"
	inst := &TunnelInstance{Generation: 12, URLKnown: true, ConnectorReady: true, Status: "REGISTERED", URL: "https://new.trycloudflare.com", DiscoveredURL: "https://new.trycloudflare.com"}
	if err := reserveTunnelInstance(id, inst); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeInstance(id, inst) })
	if MarkPublicReadyForProject(id, 12, "https://old.trycloudflare.com") {
		t.Fatal("old URL promoted replacement connector")
	}
	if MarkPublicReadyForProject(id, 0, inst.URL) {
		t.Fatal("generation zero bypassed ownership")
	}
	inst.mu.Lock()
	inst.Status = "RECONNECTING"
	inst.mu.Unlock()
	if MarkPublicReadyForProject(id, 12, inst.URL) {
		t.Fatal("previous health promoted reconnecting connector")
	}
}

func TestStopTunnelGenerationPreservesReplacement(t *testing.T) {
	const id = "stop-current-generation"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	inst := &TunnelInstance{Generation: 22, Ctx: ctx, Cancel: cancel, Status: "REGISTERED"}
	if err := reserveTunnelInstance(id, inst); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeInstance(id, inst) })
	StopTunnelForGeneration(id, 21)
	if ctx.Err() != nil {
		t.Fatal("stale stop canceled replacement")
	}
	if status, _ := GetTunnelStatusForProject(id); status != "REGISTERED" {
		t.Fatalf("replacement status = %s", status)
	}
}

func TestSpawnDoesNotClaimPublicReadiness(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses /bin/true")
	}
	core.SetStorageDir(t.TempDir())
	defer core.ResetStorageDir()
	if err := core.SaveConfig(&core.AppConfig{CloudflaredPath: "/bin/true"}); err != nil {
		t.Fatal(err)
	}
	keyring.StoreSessionSecret("tunnel", "fixture-tunnel", `{"TunnelID":"fixture-tunnel","AccountTag":"fixture-account","TunnelSecret":"fixture-secret"}`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan string, 16)
	_, err := StartNamedTunnelForProject(ctx, NamedTunnelParams{ProjectID: "readiness", RunID: "run", LocalPort: 32001, Domain: "api.example.com", AccountID: "fixture-account", APIToken: "fixture-token", TunnelID: "fixture-tunnel", ZoneID: "fixture-zone", DNSRecordID: "fixture-record"}, func(status, url string, err error) { events <- status })
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case status := <-events:
			if status == "CONNECTED" {
				t.Fatal("spawn claimed public readiness")
			}
			if status == "FAILED" || status == "RECONNECTING" {
				StopTunnelForProject("readiness")
				return
			}
		case <-deadline:
			t.Fatal("connector exit did not produce a recoverable failure")
		}
	}
}

func TestDuplicateStartBeforeNamedProvisioning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses mock shell script")
	}
	tmpDir := t.TempDir()
	core.SetStorageDir(tmpDir)
	defer core.ResetStorageDir()
	bin := filepath.Join(tmpDir, "cloudflared")
	// Hang so it stays in running/connecting state
	script := "#!/bin/sh\nif [ \"$1\" = version ]; then echo \"cloudflared version 2024.8.3\"; exit 0; fi\nwhile true; do sleep 1; done\n"
	if err := os.WriteFile(bin, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(&core.AppConfig{CloudflaredPath: bin}); err != nil {
		t.Fatal(err)
	}
	keyring.StoreSessionSecret("tunnel", "tun-dup", `{"TunnelID":"tun-dup","AccountTag":"acc-dup","TunnelSecret":"sec-dup"}`)

	var remoteCallCount int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&remoteCallCount, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewCloudflareClient(server.URL, server.Client())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	params := NamedTunnelParams{
		ProjectID:   "proj-dup",
		RunID:       "run-1",
		LocalPort:   32002,
		Domain:      "api.example.com",
		AccountID:   "acc-dup",
		APIToken:    "tok-dup",
		TunnelID:    "tun-dup",
		ZoneID:      "zone-dup",
		DNSRecordID: "dns-dup",
	}

	_, err := StartNamedTunnelForProjectWithClient(ctx, params, client, func(status, url string, err error) {})
	if err != nil {
		t.Fatalf("first start failed: %v", err)
	}
	defer StopTunnelForProject("proj-dup")

	// Attempt duplicate start with same project ID
	_, err2 := StartNamedTunnelForProjectWithClient(ctx, params, client, func(status, url string, err error) {})
	if err2 == nil {
		t.Fatal("expected duplicate start to fail")
	}
	if !strings.Contains(err2.Error(), "already running") {
		t.Fatalf("expected already running error, got: %v", err2)
	}
	// Verify zero extra remote calls occurred for the duplicate attempt
	if count := atomic.LoadInt64(&remoteCallCount); count != 0 {
		t.Fatalf("expected 0 remote calls on duplicate start, got %d", count)
	}
}

func TestURLOnlyOutputNotReady(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses mock shell script")
	}
	tmpDir := t.TempDir()
	core.SetStorageDir(tmpDir)
	defer core.ResetStorageDir()
	bin := filepath.Join(tmpDir, "cloudflared")
	// Emits trycloudflare URL only, does not emit registration line, then sleeps
	script := "#!/bin/sh\nif [ \"$1\" = version ]; then echo \"cloudflared version 2024.8.3\"; exit 0; fi\necho 'https://url-only-test.trycloudflare.com'\nwhile true; do sleep 1; done\n"
	if err := os.WriteFile(bin, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(&core.AppConfig{CloudflaredPath: bin}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	statuses := make(chan string, 16)
	go func() {
		_ = StartEphemeralTunnelWithRunID("proj-url-only", "run-1", ctx, 32003, func(status, url string, err error) {
			statuses <- status
		})
	}()

	claimedConnected := false
	sawConnecting := false
	for {
		select {
		case s := <-statuses:
			if s == "CONNECTED" {
				claimedConnected = true
			}
			if s == "CONNECTING" {
				sawConnecting = true
			}
		case <-ctx.Done():
			goto done
		}
	}
done:
	if claimedConnected {
		t.Fatal("URL-only output claimed readiness (CONNECTED)")
	}
	if !sawConnecting {
		t.Fatal("expected CONNECTING status when URL was discovered")
	}
}

func TestRegistrationWithoutReachableAPINotReady(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses mock shell script")
	}
	tmpDir := t.TempDir()
	core.SetStorageDir(tmpDir)
	defer core.ResetStorageDir()
	bin := filepath.Join(tmpDir, "cloudflared")
	// Emits registration line, but health endpoint is an unreachable port
	script := "#!/bin/sh\nif [ \"$1\" = version ]; then echo \"cloudflared version 2024.8.3\"; exit 0; fi\necho 'Registered tunnel connection connIndex=0'\nwhile true; do sleep 1; done\n"
	if err := os.WriteFile(bin, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(&core.AppConfig{CloudflaredPath: bin}); err != nil {
		t.Fatal(err)
	}
	keyring.StoreSessionSecret("tunnel", "tun-no-api", `{"TunnelID":"tun-no-api","AccountTag":"acc","TunnelSecret":"sec"}`)

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	statuses := make(chan string, 16)
	params := NamedTunnelParams{
		ProjectID:      "proj-no-api",
		RunID:          "run-1",
		LocalPort:      32004,
		Domain:         "127.0.0.1:59999", // unreachable port
		AccountID:      "acc",
		APIToken:       "tok",
		TunnelID:       "tun-no-api",
		ZoneID:         "zone",
		DNSRecordID:    "dns",
		HealthPath:     "/health",
		ExpectedStatus: 200,
	}
	go func() {
		_, _ = StartNamedTunnelForProject(ctx, params, func(status, url string, err error) {
			statuses <- status
		})
	}()

	claimedConnected := false
	for {
		select {
		case s := <-statuses:
			if s == "CONNECTED" {
				claimedConnected = true
			}
		case <-ctx.Done():
			goto done
		}
	}
done:
	if claimedConnected {
		t.Fatal("registration without reachable API claimed readiness (CONNECTED)")
	}
}

func TestStopDuringSpawnOrRegistration(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses mock shell script")
	}
	tmpDir := t.TempDir()
	core.SetStorageDir(tmpDir)
	defer core.ResetStorageDir()
	bin := filepath.Join(tmpDir, "cloudflared")
	script := "#!/bin/sh\nif [ \"$1\" = version ]; then echo \"cloudflared version 2024.8.3\"; exit 0; fi\nwhile true; do sleep 1; done\n"
	if err := os.WriteFile(bin, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(&core.AppConfig{CloudflaredPath: bin}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		_ = StartEphemeralTunnelWithRunID("proj-stop-during", "run-1", ctx, 32005, func(status, url string, err error) {})
	}()

	time.Sleep(100 * time.Millisecond)
	StopTunnelForProject("proj-stop-during")

	st, _ := GetTunnelStatusForProject("proj-stop-during")
	if st != "DISCONNECTED" {
		t.Fatalf("expected DISCONNECTED after stop, got %s", st)
	}
}
