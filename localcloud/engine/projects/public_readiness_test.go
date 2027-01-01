package projects

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestReconnectSuspendsPublicHostAndPreservesLocalGateway(t *testing.T) {
	id, g, _ := deploymentOriginFixture(t, GatewayModeGateway)
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	registry.mu.Lock()
	p := registry.projects[id]
	p.ProcessStatus, p.RunID, p.publishingCancel = "running", "reconnect-run", cancel
	before := p.EndpointGeneration
	registry.mu.Unlock()
	request := func(host string, expected int) {
		t.Helper()
		r, err := http.NewRequest(http.MethodGet, "http://"+g.Addr()+"/api/check", nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Host = host
		client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: time.Second}
		defer client.CloseIdleConnections()
		response, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != expected {
			t.Fatalf("host=%s status=%d want=%d", host, response.StatusCode, expected)
		}
	}
	request("api.example.com", http.StatusOK)
	if !updateProjectTunnelForPublication(id, "reconnect-run", 17, "RECONNECTING", "https://api.example.com") {
		t.Fatal("reconnect rejected")
	}
	request("api.example.com", http.StatusMisdirectedRequest)
	request(g.Addr(), http.StatusOK)
	p, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if p.EndpointGeneration <= before || p.TunnelURL != "" || p.PublicHealth.Status == "healthy" {
		t.Fatal("reconnect retained verified endpoint")
	}
	if !updateProjectTunnelForPublication(id, "reconnect-run", 17, "CONNECTING", "https://replacement.example.com") {
		t.Fatal("replacement rejected")
	}
	request("api.example.com", http.StatusMisdirectedRequest)
	request("replacement.example.com", http.StatusOK)
	if err := StopPublishing(id); err != nil {
		t.Fatal(err)
	}
	if updateProjectTunnelForPublication(id, "reconnect-run", 17, "CONNECTED", "https://replacement.example.com") {
		t.Fatal("stopped publication revived")
	}
	request("replacement.example.com", http.StatusMisdirectedRequest)
	request(g.Addr(), http.StatusOK)
}

func TestPublicHealthRetriesTransientFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	calls := 0
	result, err := awaitPublicBackendHealth(ctx, func(ctx context.Context) (PublicBackendHealth, error) {
		calls++
		if calls == 1 {
			return PublicBackendHealth{}, errors.New("not ready")
		}
		return PublicBackendHealth{Status: "healthy", URL: "https://api.example.com"}, nil
	})
	if err != nil || result.Status != "healthy" || calls != 2 {
		t.Fatalf("result=%+v calls=%d err=%v", result, calls, err)
	}
}

func TestPublicHealthCancellationStopsRetries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	_, err := awaitPublicBackendHealth(ctx, func(context.Context) (PublicBackendHealth, error) {
		calls++
		cancel()
		return PublicBackendHealth{Status: "healthy"}, nil
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}
