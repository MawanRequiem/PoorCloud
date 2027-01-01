package tunnel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"localcloud/engine/core"
)

func TestPinnedRegistrationFormat(t *testing.T) {
	// Format verified against connection/observer.go in cloudflared tag 2024.8.3.
	// These are constructed format fixtures, not a claim of live edge acceptance.
	for _, line := range []string{
		"2024-08-22T13:48:00Z INF Registered tunnel connection connIndex=0 connection=00000000-0000-0000-0000-000000000000 event=0 ip=192.0.2.1 location=test protocol=quic",
		`{"level":"info","event":0,"connection":"00000000-0000-0000-0000-000000000000","connIndex":0,"location":"test","ip":"192.0.2.1","protocol":"http2","message":"Registered tunnel connection"}`,
	} {
		if !connectorRegisteredRegex.MatchString(line) {
			t.Fatalf("pinned format not recognized: %s", line)
		}
	}
	if connectorRegisteredRegex.MatchString("https://fixture.trycloudflare.com") {
		t.Fatal("URL discovery accepted as registration")
	}
}

// Opt-in local acceptance: download separately, then provide its path. The
// installer verifies the catalog digest before executing any supplied bytes.
func TestSelectedCloudflaredBinaryInstallation(t *testing.T) {
	path := os.Getenv("POORCLOUD_ACCEPT_CLOUDFLARED")
	if path == "" {
		t.Skip("set POORCLOUD_ACCEPT_CLOUDFLARED to the pinned platform asset")
	}
	asset, err := getPinnedAsset()
	if err != nil {
		t.Fatal(err)
	}
	core.SetStorageDir(t.TempDir())
	defer core.ResetStorageDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, path) }))
	defer server.Close()
	asset.URL = server.URL
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	installed, err := installCloudflaredAsset(ctx, asset, server.Client(), true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := probeConnectorVersion(ctx, installed, PinnedCloudflaredVersion); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "ingress.yml")
	if err := os.WriteFile(config, []byte("tunnel: 00000000-0000-0000-0000-000000000001\ningress:\n  - hostname: api.example.com\n    service: http://127.0.0.1:8080\n  - service: http_status:404\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, installed, "tunnel", "--config", config, "ingress", "validate")
	cmd.Env = connectorEnvironment()
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pinned CLI rejected local ingress: %v: %s", err, output)
	}
}

func TestSelectedConnectorRejectsUnknownVersion(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("POSIX executable fixture")
	}
	path := filepath.Join(t.TempDir(), "connector")
	if err := os.WriteFile(path, mockExecutableContent("9999.1.1"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := probeConnectorVersion(context.Background(), path, PinnedCloudflaredVersion); err == nil {
		t.Fatal("unreviewed selected binary accepted")
	}
}
