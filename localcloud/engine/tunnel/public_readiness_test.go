package tunnel

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"localcloud/engine/core"
	"localcloud/engine/keyring"
)

func TestNamedConnectorExitPreservesDiagnostic(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses /bin/true")
	}
	core.SetStorageDir(t.TempDir())
	defer core.ResetStorageDir()
	if err := core.SaveConfig(&core.AppConfig{CloudflaredPath: "/bin/true"}); err != nil {
		t.Fatal(err)
	}
	keyring.StoreSessionSecret("tunnel", "readiness-exit", `{"TunnelID":"readiness-exit","AccountTag":"account","TunnelSecret":"fixture"}`)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	failed := make(chan struct{}, 1)
	_, err := StartNamedTunnelForProject(ctx, NamedTunnelParams{ProjectID: "named-exit-diagnostic", Generation: 23, LocalPort: 32002, Domain: "api.example.com", AccountID: "account", APIToken: "fixture-token", TunnelID: "readiness-exit", ZoneID: "zone", DNSRecordID: "record"}, func(status, _ string, _ error) {
		if status == "FAILED" || status == "RECONNECTING" {
			failed <- struct{}{}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-failed:
	case <-ctx.Done():
		t.Fatal("connector exit was not reported")
	}
	StopTunnelForGeneration("named-exit-diagnostic", 23)
	if message := GetTunnelLastError("named-exit-diagnostic"); !strings.Contains(message, "connector exited") {
		t.Fatalf("terminal diagnostic lost: %q", message)
	}
}

func TestStopNamedPublicationCancelsProvisioningRequest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses /bin/true")
	}
	core.SetStorageDir(t.TempDir())
	defer core.ResetStorageDir()
	if err := core.SaveConfig(&core.AppConfig{CloudflaredPath: "/bin/true"}); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	requestCanceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(entered)
		<-r.Context().Done()
		close(requestCanceled)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := StartNamedTunnelForProjectWithClient(ctx, NamedTunnelParams{ProjectID: "provision-cancel", Generation: 19, LocalPort: 32001, Domain: "api.example.com", AccountID: "account", APIToken: "fixture-token"}, NewCloudflareClient(server.URL, server.Client()), nil)
		done <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("provisioning request did not start")
	}
	StopTunnelForGeneration("provision-cancel", 19)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled provisioning succeeded")
		}
	case <-ctx.Done():
		t.Fatal("stop did not cancel provisioning")
	}
	select {
	case <-requestCanceled:
	case <-ctx.Done():
		t.Fatal("HTTP provisioning request survived stop")
	}
}

func TestConnectorRegistrationDoesNotExtendPublicReadinessDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX executable")
	}
	path := filepath.Join(t.TempDir(), "connector")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nif [ \"$1\" = version ]; then echo \"cloudflared version 2024.8.3\"; exit 0; fi\necho https://deadline.trycloudflare.com\necho 'Registered tunnel connection'\nexec sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	instance := &TunnelInstance{readinessDeadline: time.Now().Add(150 * time.Millisecond)}
	registered := false
	started := time.Now()
	err := startCloudflaredProcess(context.Background(), instance, path, 32000, func(status, _ string, _ error) {
		if status == "REGISTERED" {
			registered = true
		}
	})
	if !registered || err == nil || !strings.Contains(err.Error(), "public readiness deadline") {
		t.Fatalf("registered=%v err=%v", registered, err)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("registration extended the readiness deadline")
	}
	if instance.readinessCtx.Err() == nil {
		t.Fatal("exited connector retained its public probe context")
	}
}

func TestReadinessAttemptsShareDeadlineAndRejectOldProbe(t *testing.T) {
	const id = "attempt-readiness"
	// Start partway through the original budget so a reset is observable
	// even when all three attempts happen in the same clock tick.
	instance := &TunnelInstance{
		Generation: 42, Status: "REGISTERED", URL: "https://api.example.com",
		readinessDeadline: time.Now().Add(publicationReadinessTimeout / 2),
	}
	if err := reserveTunnelInstance(id, instance); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeInstance(id, instance) })
	first, cancelFirst := beginConnectorReadiness(instance, context.Background())
	defer cancelFirst()
	probe, err := BeginPublicReadinessProbe(id, 42)
	if err != nil {
		t.Fatal(err)
	}
	second, cancelSecond := beginConnectorReadiness(instance, context.Background())
	defer cancelSecond()
	deadline1, _ := first.Deadline()
	deadline2, _ := second.Deadline()
	if first.Err() == nil || !deadline1.Equal(deadline2) {
		t.Fatal("retry retained old probe or extended deadline")
	}
	if probe.Complete() {
		t.Fatal("old attempt promoted replacement at the same URL")
	}
	current, err := BeginPublicReadinessProbe(id, 42)
	if err != nil {
		t.Fatal(err)
	}
	if !current.Complete() {
		t.Fatal("current attempt could not become ready")
	}
	third, cancelThird := beginConnectorReadiness(instance, context.Background())
	defer cancelThird()
	deadline3, _ := third.Deadline()
	if !deadline3.After(deadline2) {
		t.Fatal("healthy publication did not get a new recovery budget")
	}
}

func TestReadinessUsesReservationDeadline(t *testing.T) {
	deadline := time.Now().Add(-time.Second)
	instance := &TunnelInstance{readinessDeadline: deadline}
	ctx, cancel := beginConnectorReadiness(instance, context.Background())
	defer cancel()
	if ctx.Err() != context.DeadlineExceeded {
		t.Fatal("expired reservation acquired a fresh startup timeout")
	}
}
