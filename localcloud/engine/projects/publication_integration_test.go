package projects

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"localcloud/engine/core"
	"localcloud/engine/keyring"
	"localcloud/engine/tunnel"
)

func TestPublicationStaticBuildHelper(t *testing.T) {
	if os.Getenv("POORCLOUD_R04_BUILD") != "1" {
		return
	}
	if os.Getenv("FAIL_PUBLIC_BUILD") == "1" {
		os.Exit(7)
	}
	if err := os.MkdirAll("dist", 0700); err != nil {
		os.Exit(8)
	}
	if err := os.WriteFile("dist/index.html", []byte("frontend|"+os.Getenv("VITE_API_URL")+"|"), 0600); err != nil {
		os.Exit(9)
	}
}

func publicationApplicationFixture(t *testing.T, frontendEnv map[string]string) (string, ProjectConfig) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("connector fixture uses POSIX executable")
	}
	storage := t.TempDir()
	core.SetStorageDir(storage)
	t.Cleanup(core.ResetStorageDir)
	bin := filepath.Join(storage, "connector")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nif [ \"$1\" = version ]; then echo \"cloudflared version 2024.8.3\"; exit 0; fi\necho 'Registered tunnel connection connIndex=0'\nexec sleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(&core.AppConfig{CloudflaredPath: bin}); err != nil {
		t.Fatal(err)
	}
	keyring.StoreSessionSecret("provider.cloudflare", "publication-fixture", "fixture-token")
	keyring.StoreSessionSecret("tunnel", "publication-fixture-tunnel", `{"TunnelID":"publication-fixture-tunnel","AccountTag":"account","TunnelSecret":"fixture"}`)
	id, cfg := applicationFixture(t, true, frontendEnv)
	cfg.Publishing = PublishingConfig{Mode: PublishingModeNamed, Target: PublicationTargetAPI, ConnectionID: "publication-fixture", AccountID: "account", Hostname: "api.example.com", TunnelID: "publication-fixture-tunnel", ZoneID: "zone", DNSRecordID: "record"}
	cfg.BackendEndpoint = &BackendEndpointConfig{Mode: EndpointModeTunnel, GatewayMode: GatewayModeDirect, Bindings: []EndpointBinding{{Consumer: EndpointConsumerBrowser, EnvKey: "VITE_API_URL"}}}
	cfg.Services[1].Health.StartupSeconds = 5
	if err := UpdateProjectSettings(id, cfg, 1); err != nil {
		t.Fatal(err)
	}
	// Resource IDs are server-owned, not writable through settings.
	if err := changeProject(id, func(p *Project) error {
		p.Config.Publishing.TunnelID, p.Config.Publishing.ZoneID, p.Config.Publishing.DNSRecordID = cfg.Publishing.TunnelID, cfg.Publishing.ZoneID, cfg.Publishing.DNSRecordID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return id, cfg
}

func TestPublicBackendFrontendStartupSequence(t *testing.T) {
	for _, outcome := range []string{"success", "gateway_success", "static_success", "static_gateway_success", "static_failure", "static_recovery_without_build", "frontend_failure", "publication_failure", "stop_publication", "stop_application", "cancel_operation"} {
		t.Run(outcome, func(t *testing.T) {
			env := map[string]string{}
			if outcome == "frontend_failure" {
				env["POORCLOUD_EXIT_EARLY"] = "1"
			}
			id, cfg := publicationApplicationFixture(t, env)
			gatewayAPI := strings.Contains(outcome, "gateway")
			if gatewayAPI {
				cfg.BackendEndpoint.GatewayMode, cfg.BackendEndpoint.APIPrefix, cfg.BackendEndpoint.StripPrefix = GatewayModeGateway, "/api", true
				if err := changeProject(id, func(p *Project) error { p.Config.BackendEndpoint = cfg.BackendEndpoint; return nil }); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasPrefix(outcome, "static_") {
				root := cfg.Services[1].RootDir
				frontend := r04StaticConfig(t, root, false).Services[0]
				frontend.ServiceID, frontend.Role = "frontend", ServiceRoleFrontend
				frontend.BuildCommand.Args = []string{"-test.run=^TestPublicationStaticBuildHelper$"}
				if outcome == "static_failure" {
					frontend.EnvBindings["FAIL_PUBLIC_BUILD"] = "1"
				}
				cfg.Services[1] = frontend
				if err := changeProject(id, func(p *Project) error { p.Config.Services[1] = frontend; return nil }); err != nil {
					t.Fatal(err)
				}
			}
			if outcome == "publication_failure" {
				appConfig, err := core.LoadConfig()
				if err != nil {
					t.Fatal(err)
				}
				appConfig.CloudflaredPath = filepath.Join(t.TempDir(), "missing-connector")
				if err := core.SaveConfig(appConfig); err != nil {
					t.Fatal(err)
				}
			}
			target, _ := url.Parse(serviceURL(cfg.Services[0]))
			proxy := httputil.NewSingleHostReverseProxy(target)
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				once.Do(func() { close(entered) })
				select {
				case <-release:
					if gatewayAPI {
						p, err := SnapshotProject(id)
						if err != nil {
							w.WriteHeader(503)
							return
						}
						gatewayTarget, _ := url.Parse(p.gatewayURL)
						gatewayProxy := httputil.NewSingleHostReverseProxy(gatewayTarget)
						r.Host = "api.example.com"
						gatewayProxy.ServeHTTP(w, r)
					} else {
						proxy.ServeHTTP(w, r)
					}
				case <-r.Context().Done():
				}
			}))
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Error("pre-provisioned fixture unexpectedly called provider API")
				w.WriteHeader(500)
			}))
			defer provider.Close()
			defer cancel()
			done := make(chan error, 1)
			operation, err := PublishApplicationOperation(id, 2, ApplicationCallbacks{ReuseBuildsOnly: outcome == "static_recovery_without_build", publicProbeIO: network, cloudflareClient: tunnel.NewCloudflareClient(provider.URL, provider.Client()), OnTunnelStatus: func(_ string, status string, _ string, err error) {
				if err != nil {
					t.Logf("publication %s: %v", status, err)
				}
			}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := PublishApplicationOperation(id, 2, ApplicationCallbacks{}); err == nil {
				t.Fatal("duplicate publication admitted")
			}
			go func() {
				for {
					state, err := GetProjectOperation(operation.ID)
					if err != nil {
						done <- err
						return
					}
					if state.Status != "running" {
						if state.Status == "succeeded" {
							done <- nil
						} else {
							done <- fmt.Errorf("%s: %s", state.Status, state.Message)
						}
						return
					}
					select {
					case <-ctx.Done():
						done <- ctx.Err()
						return
					case <-time.After(20 * time.Millisecond):
					}
				}
			}()
			select {
			case <-entered:
			case err := <-done:
				if outcome == "publication_failure" && err != nil {
					p, snapshotErr := SnapshotProject(id)
					if snapshotErr != nil {
						t.Fatal(snapshotErr)
					}
					if p.serviceRuns["frontend"] != nil || p.TunnelURL != "" || p.PublishingStatus != "failed" {
						t.Fatal("failed publication started frontend or invented an endpoint")
					}
					applicationGET(t, serviceURL(cfg.Services[0])+"/health", http.StatusOK)
					if err := StopApplication(id); err != nil {
						t.Fatal(err)
					}
					return
				}
				t.Fatalf("startup ended before public health: %v", err)
			case <-ctx.Done():
				t.Fatal("public health did not start")
			}
			p, err := SnapshotProject(id)
			if err != nil {
				t.Fatal(err)
			}
			if (!gatewayAPI && p.gateway != nil) || p.serviceRuns["frontend"] != nil || p.serviceRuns["backend"].health != "healthy" {
				t.Fatal("frontend/gateway preceded backend public readiness")
			}
			applicationGET(t, serviceURL(cfg.Services[0])+"/health", http.StatusOK)
			if outcome == "stop_publication" {
				if err := StopPublishing(id); err != nil {
					t.Fatal(err)
				}
			} else if outcome == "cancel_operation" {
				if err := CancelProjectOperation(operation.ID); err != nil {
					t.Fatal(err)
				}
			} else if outcome == "stop_application" {
				if err := StopApplication(id); err != nil {
					t.Fatal(err)
				}
			} else {
				close(release)
			}
			select {
			case err = <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("startup did not finish promptly after its prerequisite resolved")
			}
			p, snapshotErr := SnapshotProject(id)
			if snapshotErr != nil {
				t.Fatal(snapshotErr)
			}
			if strings.HasSuffix(outcome, "success") {
				if err != nil {
					t.Fatal(err)
				}
				if p.PublishingStatus != "connected" || p.PublicHealth.Status != "healthy" || p.gateway == nil {
					t.Fatal("successful sequence lost publication or local gateway")
				}
				body := applicationGET(t, p.gatewayURL+"/", http.StatusOK)
				binding := "https://api.example.com"
				if gatewayAPI {
					binding += "/api"
				}
				if !strings.Contains(body, "frontend|"+binding+"|") {
					t.Fatalf("frontend did not receive verified public binding: %q", body)
				}
				// Finishing/canceling the completed operation must not stop its app.
				_ = CancelProjectOperation(operation.ID)
				time.Sleep(100 * time.Millisecond)
				applicationGET(t, p.gatewayURL+"/", http.StatusOK)
				if err := StopPublishing(id); err != nil {
					t.Fatal(err)
				}
				applicationGET(t, p.gatewayURL+"/", http.StatusOK)
				applicationGET(t, serviceURL(cfg.Services[0])+"/health", http.StatusOK)
				retry, err := PublishApplicationOperation(id, 2, ApplicationCallbacks{publicProbeIO: network, cloudflareClient: tunnel.NewCloudflareClient(provider.URL, provider.Client())})
				if err != nil {
					t.Fatal(err)
				}
				waitPublicationOperation(t, retry.ID, "succeeded")
				republished, err := SnapshotProject(id)
				if err != nil {
					t.Fatal(err)
				}
				if republished.RunID != p.RunID || republished.serviceRuns["frontend"].runID != p.serviceRuns["frontend"].runID {
					t.Fatal("publishing replaced application or frontend")
				}
				stopPublicationOwner(id, p.RunID, p.PublicationGeneration)
				current, _ := SnapshotProject(id)
				if current.PublishingStatus != "connected" {
					t.Fatal("old publication owner stopped replacement")
				}
			} else {
				if err == nil {
					t.Fatal("failed/canceled startup reported success")
				}
				if outcome == "static_recovery_without_build" && !strings.Contains(err.Error(), "requires a current successful build") {
					t.Fatalf("recovery did not defer missing build: %v", err)
				}
				if outcome == "frontend_failure" || outcome == "static_failure" || outcome == "static_recovery_without_build" {
					if p.ProcessStatus != "partial" || p.PublishingStatus != "connected" {
						t.Fatalf("frontend failure lost healthy backend/publication: %s/%s", p.ProcessStatus, p.PublishingStatus)
					}
					applicationGET(t, serviceURL(cfg.Services[0])+"/health", http.StatusOK)
				} else if p.serviceRuns["frontend"] != nil {
					t.Fatal("canceled public prerequisite started a frontend")
				}
			}
			if err := StopApplication(id); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func waitPublicationOperation(t *testing.T, id, status string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		state, err := GetProjectOperation(id)
		if err != nil {
			t.Fatal(err)
		}
		if state.Status != "running" {
			if state.Status != status {
				t.Fatalf("operation = %+v, want %s", state, status)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("publication operation did not finish")
}

func TestStandaloneWebsitePublication(t *testing.T) {
	for _, static := range []bool{false, true} {
		t.Run(fmt.Sprintf("static_%t", static), func(t *testing.T) {
			id, cfg := publicationApplicationFixture(t, nil)
			frontend := cfg.Services[1]
			if static {
				frontend = r04StaticConfig(t, frontend.RootDir, false).Services[0]
				if err := os.WriteFile(filepath.Join(frontend.RootDir, "content.txt"), []byte("published-static"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cfg.Services, cfg.BackendEndpoint = []ServiceConfig{frontend}, nil
			cfg.Publishing.Target = PublicationTargetSite
			if err := changeProject(id, func(p *Project) error { p.Config = cfg; return nil }); err != nil {
				t.Fatal(err)
			}
			if static {
				build, err := BuildService(id, frontend.ServiceID, 2)
				if err != nil {
					t.Fatal(err)
				}
				waitPublicationOperation(t, build.ID, "succeeded")
			}
			_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				p, err := SnapshotProject(id)
				if err != nil {
					w.WriteHeader(503)
					return
				}
				local := serviceURL(frontend)
				if static {
					local = p.gatewayURL
					r.Host = "api.example.com"
				}
				target, _ := url.Parse(local)
				httputil.NewSingleHostReverseProxy(target).ServeHTTP(w, r)
			}))
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { t.Error("unexpected provider call"); w.WriteHeader(500) }))
			defer provider.Close()
			op, err := PublishApplicationOperation(id, 2, ApplicationCallbacks{publicProbeIO: network, cloudflareClient: tunnel.NewCloudflareClient(provider.URL, provider.Client())})
			if err != nil {
				t.Fatal(err)
			}
			waitPublicationOperation(t, op.ID, "succeeded")
			p, _ := SnapshotProject(id)
			if p.PublicHealth.Status != "healthy" || p.PublishingStatus != "connected" {
				t.Fatal("website was not verified")
			}
			if err := StopPublishing(id); err != nil {
				t.Fatal(err)
			}
			local := serviceURL(frontend)
			if static {
				local = p.gatewayURL
			}
			applicationGET(t, local+"/", http.StatusOK)
			if err := StopApplication(id); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPublicationReconnectRejectsPreviouslyBuiltStaticFrontend(t *testing.T) {
	id, _, storage := deploymentOriginFixture(t, GatewayModeGateway)
	core.SetStorageDir(storage)
	t.Cleanup(core.ResetStorageDir)
	root := t.TempDir()
	r04WriteContent(t, root, "A")
	static := r04StaticConfig(t, root, false).Services[0]
	static.Role = ServiceRoleFrontend
	if err := changeProject(id, func(p *Project) error {
		p.Config.Services = append(p.Config.Services, static)
		p.Config.Services[0].Health.Path = "/api/health"
		p.Config.AuthorizedRoots = append(p.Config.AuthorizedRoots, root)
		p.Config.VercelDelivery = &VercelDeliveryConfig{DeliveryMode: VercelDeliveryStatic, SourceServiceID: static.ServiceID}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	registry.mu.Lock()
	p := registry.projects[id]
	p.RunID, p.ProcessStatus, p.publishingCancel = "artifact-reconnect", "running", cancel
	registry.mu.Unlock()
	built := r04Build(t, id, static.ServiceID, 1)
	if built.Status != "succeeded" || built.ArtifactID == "" {
		t.Fatalf("build failed: %+v", built)
	}
	before, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if !updateProjectTunnelForPublication(id, "artifact-reconnect", 17, "RECONNECTING", "") {
		t.Fatal("reconnect rejected")
	}
	if !updateProjectTunnelForPublication(id, "artifact-reconnect", 17, "CONNECTING", "https://replacement.example.com") {
		t.Fatal("replacement rejected")
	}
	_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	if _, err := checkPublicBackend(context.Background(), id, 1, network); err != nil {
		t.Fatal(err)
	}
	if !updateProjectTunnelForPublication(id, "artifact-reconnect", 17, "CONNECTED", "https://replacement.example.com") {
		t.Fatal("verified replacement rejected")
	}
	after, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if after.ConfigRevision != before.ConfigRevision || after.Builds[static.ServiceID] != before.Builds[static.ServiceID] || after.EndpointGeneration == before.EndpointGeneration {
		t.Fatal("reconnect changed build/config instead of invalidating endpoint identity")
	}
	_, err = PrepareVercelStaticDeployment(context.Background(), id, 1, func(string, string) (string, error) { return "fixture-token", nil }, nil)
	if err == nil || !strings.Contains(err.Error(), "changed since frontend build") {
		t.Fatalf("stale artifact was not rejected before provider access: %v", err)
	}
	closeStaticArtifactRuntime(id, static.ServiceID)
}
