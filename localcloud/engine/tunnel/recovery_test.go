package tunnel

import (
	"context"
	"errors"
	"fmt"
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

func TestNamedConnectorRecoversWithoutProvisioningAgain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX executable")
	}
	dir := t.TempDir()
	core.SetStorageDir(dir)
	defer core.ResetStorageDir()
	bin := filepath.Join(dir, "connector")
	script := "#!/bin/sh\nif [ \"$1\" = version ]; then echo \"cloudflared version 2024.8.3\"; exit 0; fi\nif [ ! -f \"$0.count\" ]; then echo 1 > \"$0.count\"; exit 1; fi\necho 2 > \"$0.count\"\necho 'Registered tunnel connection connIndex=0'\nexec sleep 30\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(&core.AppConfig{CloudflaredPath: bin}); err != nil {
		t.Fatal(err)
	}
	keyring.StoreSessionSecret("tunnel", "recovery-tunnel", `{"TunnelID":"recovery-tunnel","AccountTag":"account","TunnelSecret":"fixture"}`)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(500) }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	ready := make(chan bool, 1)
	const id = "named-recovery"
	prov, err := StartNamedTunnelForProjectWithClient(ctx, NamedTunnelParams{ProjectID: id, Generation: 31, LocalPort: 32001, Domain: "api.example.com", AccountID: "account", APIToken: "fixture-token", TunnelID: "recovery-tunnel", ZoneID: "zone", DNSRecordID: "record"}, NewCloudflareClient(server.URL, server.Client()), func(status, _ string, _ error) {
		if status == "REGISTERED" {
			probe, err := BeginPublicReadinessProbe(id, 31)
			ready <- err == nil && probe.Complete()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { StopTunnelForGeneration(id, 31) })
	manager.mu.Lock()
	reserved := manager.instances[id]
	manager.mu.Unlock()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("replacement did not pass readiness")
		}
	case <-ctx.Done():
		t.Fatal("connector did not recover")
	}
	manager.mu.Lock()
	current := manager.instances[id]
	manager.mu.Unlock()
	if current != reserved || prov.TunnelID != "recovery-tunnel" || requests.Load() != 0 {
		t.Fatal("retry replaced reservation or repeated provisioning")
	}
	data, err := os.ReadFile(bin + ".count")
	if err != nil || strings.TrimSpace(string(data)) != "2" {
		t.Fatalf("attempt evidence=%q err=%v", data, err)
	}
	reserved.mu.Lock()
	config, creds := reserved.ConfigPath, reserved.CredsPath
	reserved.mu.Unlock()
	for _, path := range []string{config, creds} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("retry lost owned file: %v", err)
		}
	}
	StopTunnelForGeneration(id, 31)
	for _, path := range []string{config, creds} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("stop retained owned file: %s", path)
		}
	}
}

func TestConnectorRetryExhaustionAndStopDuringBackoff(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			id := "retry-" + t.Name()
			instance := &TunnelInstance{ProjectID: id, Generation: 7, Ctx: ctx, Cancel: cancel, Status: "CONNECTING", Done: make(chan struct{})}
			if err := reserveTunnelInstance(id, instance); err != nil {
				t.Fatal(err)
			}
			attempts, waits, cleaned := 0, 0, false
			runReservedConnectorWithWait(instance, "https://api.example.com", func(context.Context) error { attempts++; return errors.New("fixture process exit") }, func(string, string, error) {}, func() { cleaned = true }, func(ctx context.Context, delay time.Duration) bool {
				waits++
				if delay <= 0 || delay > 17*time.Second {
					t.Fatalf("unbounded delay %s", delay)
				}
				if stop {
					cancel()
					return waitConnectorBackoff(ctx, delay)
				}
				return true
			})
			if !cleaned {
				t.Fatal("owner did not clean up")
			}
			select {
			case <-instance.Done:
			default:
				t.Fatal("owner did not finish")
			}
			if stop {
				if attempts != 1 || waits != 1 {
					t.Fatalf("stop admitted more attempts: %d/%d", attempts, waits)
				}
			} else {
				if attempts != 5 || waits != 4 || !strings.Contains(GetTunnelLastError(id), "exhausted 5") {
					t.Fatalf("attempts=%d waits=%d error=%q", attempts, waits, GetTunnelLastError(id))
				}
			}
		})
	}
}

func TestNamedPublicationsOwnDistinctConfigFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX executable")
	}
	dir := t.TempDir()
	core.SetStorageDir(dir)
	defer core.ResetStorageDir()
	bin := filepath.Join(dir, "connector")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nif [ \"$1\" = version ]; then echo \"cloudflared version 2024.8.3\"; exit 0; fi\nexec sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(&core.AppConfig{CloudflaredPath: bin}); err != nil {
		t.Fatal(err)
	}
	keyring.StoreSessionSecret("tunnel", "shared-fixture", `{"TunnelID":"shared-fixture","AccountTag":"account","TunnelSecret":"fixture"}`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	paths := make([]string, 0, 2)
	for _, id := range []string{"config-owner-a", "config-owner-b"} {
		_, err := StartNamedTunnelForProject(ctx, NamedTunnelParams{ProjectID: id, Generation: 1, LocalPort: 32001, Domain: "api.example.com", AccountID: "account", APIToken: "fixture", TunnelID: "shared-fixture", ZoneID: "zone", DNSRecordID: "record"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { StopTunnelForGeneration(id, 1) })
		manager.mu.Lock()
		instance := manager.instances[id]
		manager.mu.Unlock()
		instance.mu.Lock()
		paths = append(paths, instance.ConfigPath)
		instance.mu.Unlock()
	}
	if paths[0] == paths[1] {
		t.Fatal("publications share a mutable ingress configuration")
	}
	StopTunnelForGeneration("config-owner-a", 1)
	if _, err := os.Stat(paths[0]); !os.IsNotExist(err) {
		t.Fatal("stopped owner retained its configuration")
	}
	if _, err := os.Stat(paths[1]); err != nil {
		t.Fatalf("stopping one publication removed another's configuration: %v", err)
	}
}
