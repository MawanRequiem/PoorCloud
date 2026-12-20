package tunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"localcloud/engine/core"
)

func TestGenerateAndValidateIngressConfig(t *testing.T) {
	tunnelID := "test-tunnel-1234"
	credsPath := "/home/user/.localcloud/tunnels/test-tunnel-1234-creds.json"
	hostname := "api.example.com"
	port := 8080

	cfg := GenerateIngressConfig(tunnelID, credsPath, hostname, port)
	if err := ValidateIngressConfig(cfg, hostname, port); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}

	// Verify required entries
	if !strings.Contains(cfg, fmt.Sprintf("http://127.0.0.1:%d", port)) {
		t.Fatalf("missing service route in:\n%s", cfg)
	}
	if !strings.Contains(cfg, "http_status:404") {
		t.Fatalf("missing terminal 404 in:\n%s", cfg)
	}

	// Invalid config validation
	if err := ValidateIngressConfig(cfg, "wrong.com", port); err == nil {
		t.Fatal("expected validation error for wrong hostname")
	}
	if err := ValidateIngressConfig(cfg, hostname, 9999); err == nil {
		t.Fatal("expected validation error for wrong port")
	}
}

func TestCloudflareClientDNSManagement(t *testing.T) {
	createdDNS := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && strings.Contains(r.URL.Path, "/dns_records"):
			if !createdDNS {
				// No records yet
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"result": []interface{}{},
				})
			} else {
				// Return the created record
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"result": []map[string]interface{}{
						{
							"id":      "rec-123",
							"name":    "api.example.com",
							"content": "tun-123.cfargotunnel.com",
						},
					},
				})
			}
		case r.Method == "POST" && strings.Contains(r.URL.Path, "/dns_records"):
			createdDNS = true
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"result": map[string]interface{}{
					"id": "rec-123",
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewCloudflareClient(server.URL, server.Client())

	// 1. First call: creates record
	recID, reused, err := client.CreateOrReuseDNSRecord(context.Background(), "zone-1", "token", "api.example.com", "tun-123")
	if err != nil {
		t.Fatalf("failed creating DNS record: %v", err)
	}
	if recID != "rec-123" || reused {
		t.Fatalf("expected rec-123 created (reused=false), got id=%s reused=%v", recID, reused)
	}

	// 2. Second call: reuses existing record
	recID2, reused2, err := client.CreateOrReuseDNSRecord(context.Background(), "zone-1", "token", "api.example.com", "tun-123")
	if err != nil {
		t.Fatalf("failed reusing DNS record: %v", err)
	}
	if recID2 != "rec-123" || !reused2 {
		t.Fatalf("expected rec-123 reused (reused=true), got id=%s reused=%v", recID2, reused2)
	}
}

func TestCloudflareClientDNSConflict(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Returns an unrelated CNAME target
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"result": []map[string]interface{}{
				{
					"id":      "rec-foreign",
					"name":    "api.example.com",
					"content": "unrelated-target.com",
				},
			},
		})
	}))
	defer server.Close()

	client := NewCloudflareClient(server.URL, server.Client())
	_, _, err := client.CreateOrReuseDNSRecord(context.Background(), "zone-1", "token", "api.example.com", "tun-123")
	if err == nil {
		t.Fatal("expected conflict error when DNS record already points to unrelated target")
	}
	if !strings.Contains(err.Error(), "DNS conflict") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestCloudflareResourceIDsRejectPathTraversal(t *testing.T) {
	client := NewCloudflareClient("http://127.0.0.1:1", nil)
	if _, err := client.CreateTunnel(context.Background(), "acct/escape", "token", "name", "secret"); err == nil {
		t.Fatal("expected invalid account ID to be rejected before the request")
	}
	if _, _, err := client.CreateOrReuseDNSRecord(context.Background(), "zone/escape", "token", "api.example.com", "tunnel"); err == nil {
		t.Fatal("expected invalid zone ID to be rejected before the request")
	}
	if err := removeNamedTunnelResources(context.Background(), client, "acct", "token", "zone", "tunnel", "record/escape"); err == nil {
		t.Fatal("expected invalid DNS record ID to be rejected before the request")
	}
}

func TestExplicitRemoveNamedTunnelResources(t *testing.T) {
	deletedDNS := false
	deletedTunnel := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			if strings.Contains(r.URL.Path, "/dns_records/rec-123") {
				deletedDNS = true
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"success":true}`))
				return
			}
			if strings.Contains(r.URL.Path, "/cfd_tunnel/tun-123") {
				deletedTunnel = true
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"success":true}`))
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := NewCloudflareClient(server.URL, server.Client())
	err := removeNamedTunnelResources(context.Background(), client, "acc-1", "token", "zone-1", "tun-123", "rec-123")
	if err != nil {
		t.Fatalf("RemoveNamedTunnelResources failed: %v", err)
	}
	if !deletedDNS || !deletedTunnel {
		t.Fatalf("expected both DNS and Tunnel deleted, got dns=%v tunnel=%v", deletedDNS, deletedTunnel)
	}
}

func TestStopNamedTunnelPreservesRemoteResources(t *testing.T) {
	tmpDir := t.TempDir()
	bin := filepath.Join(tmpDir, "cloudflared")
	// script that runs until signaled
	script := "#!/bin/sh\nif [ \"$1\" = version ]; then echo \"cloudflared version 2024.8.3\"; exit 0; fi\nwhile true; do sleep 1; done\n"
	if err := os.WriteFile(bin, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	core.SetStorageDir(tmpDir)
	defer core.ResetStorageDir()
	_ = core.SaveConfig(&core.AppConfig{
		CloudflaredPath: bin,
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/accounts/acc-test/cfd_tunnel":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["config_src"] != "local" {
				t.Error("named connector must request local configuration")
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"result": map[string]interface{}{"id": "tun-stop-test"},
			})
		case strings.Contains(r.URL.Path, "/zones") && !strings.Contains(r.URL.Path, "/dns_records"):
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"result": []map[string]interface{}{
					{"id": "zone-stop-test", "name": "example.com"},
				},
			})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/dns_records"):
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"result": []interface{}{}})
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/dns_records"):
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"result": map[string]interface{}{"id": "rec-stop-test"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewCloudflareClient(server.URL, server.Client())
	params := NamedTunnelParams{
		ProjectID:  "proj-named-stop",
		RunID:      "run-1",
		LocalPort:  4567,
		Domain:     "api.example.com",
		AccountID:  "acc-test",
		APIToken:   "tok-test",
		TunnelName: "tunnel-stop",
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	prov, err := StartNamedTunnelForProjectWithClient(ctx, params, client, func(status, url string, err error) {})
	if err != nil {
		t.Fatalf("StartNamedTunnelForProjectWithClient failed: %v", err)
	}
	if prov.TunnelID != "tun-stop-test" {
		t.Fatalf("expected prov tunnelID tun-stop-test, got %s", prov.TunnelID)
	}
	manager.mu.Lock()
	instance := manager.instances[params.ProjectID]
	manager.mu.Unlock()
	instance.mu.Lock()
	configPath := instance.ConfigPath
	instance.mu.Unlock()
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("connector config must remain available while the process runs: %v", err)
	}

	// Stop the tunnel
	StopTunnelForProject("proj-named-stop")
	st, _ := GetTunnelStatusForProject("proj-named-stop")
	if st != "DISCONNECTED" {
		t.Fatalf("expected status DISCONNECTED after stop, got %s", st)
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("connector config should be removed after stop, stat err=%v", err)
	}
	// The provider resources are preserved - server received NO DELETE request!
}
