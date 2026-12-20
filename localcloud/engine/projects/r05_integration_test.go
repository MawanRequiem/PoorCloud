package projects

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"localcloud/engine/operations"
)

func TestR05LocalStartPreservesSavedPublishingWithoutStartingIt(t *testing.T) {
	for _, topology := range []string{"frontend", "backend", "pair"} {
		t.Run(topology, func(t *testing.T) {
			id, cfg := applicationFixture(t, topology == "pair", nil)
			if topology == "backend" {
				cfg.Services[0].Role = ServiceRoleBackend
			}
			// A missing named connection cannot create a real remote resource,
			// even if a regression accidentally reaches the publishing path.
			cfg.Publishing = PublishingConfig{
				Mode: PublishingModeNamed, Target: PublicationTargetSite,
				ConnectionID: "r05-local-only-no-token", Hostname: "r05-never-publish.example.com",
			}
			if err := UpdateProjectSettings(id, cfg, 1); err != nil {
				t.Fatal(err)
			}
			var publicationEvents atomic.Int32
			if err := StartApplication(id, ApplicationCallbacks{
				OnTunnelStatus: func(string, string, string, error) { publicationEvents.Add(1) },
			}); err != nil {
				t.Fatal(err)
			}
			p, err := SnapshotProject(id)
			if err != nil {
				t.Fatal(err)
			}
			if p.publishingCancel != nil || p.PublicationGeneration != 0 || p.TunnelURL != "" || p.TunnelStatus != "DISCONNECTED" || publicationEvents.Load() != 0 {
				t.Fatal("local startup reserved or attempted publication")
			}
			if p.Config.Publishing.Mode != PublishingModeNamed {
				t.Fatal("local startup erased the saved publishing preference")
			}
			entry := serviceURL(cfg.Services[0])
			if topology == "pair" {
				entry = p.gatewayURL
				applicationGET(t, entry+"/api/check", http.StatusOK)
			}
			applicationGET(t, entry+"/", http.StatusOK)
			if err := StopApplication(id); err != nil {
				t.Fatal(err)
			}
			if publicationEvents.Load() != 0 {
				t.Fatal("local-only lifetime emitted provider activity")
			}
		})
	}
}

func TestLocalStartPublicBackendRequirementDoesNotPublish(t *testing.T) {
	id, cfg := applicationFixture(t, true, nil)
	cfg.BackendEndpoint = &BackendEndpointConfig{Mode: EndpointModeTunnel}
	cfg.Publishing = PublishingConfig{Mode: PublishingModeNamed, Target: PublicationTargetAPI, ConnectionID: "no-provider-token", Hostname: "never-publish.example.com"}
	if err := UpdateProjectSettings(id, cfg, 1); err != nil {
		t.Fatal(err)
	}
	var events atomic.Int32
	err := StartApplication(id, ApplicationCallbacks{OnTunnelStatus: func(string, string, string, error) { events.Add(1) }})
	if err == nil || !strings.Contains(err.Error(), "Publish API") {
		t.Fatalf("expected explicit Publish API prerequisite, got %v", err)
	}
	p, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if p.RunID != "" || p.PublicationGeneration != 0 || p.publishingCancel != nil || events.Load() != 0 {
		t.Fatal("Start locally started services or publication")
	}
}

func TestR05PublicHealthChangeInvalidatesVercelArtifact(t *testing.T) {
	r04Reset(t)
	root := t.TempDir()
	r04WriteContent(t, root, "A")
	cfg := r04StaticConfig(t, root, false)
	cfg.Services[0].Role = ServiceRoleFrontend
	cfg.BackendEndpoint = &BackendEndpointConfig{Mode: EndpointModeExternal, EndpointURL: "https://api.example.com/v1"}
	cfg.Frontend = &FrontendConfig{
		ConnectionID: "r05-no-provider-calls", ProjectID: "prj_r05", Target: FrontendTargetPreview,
		Bindings: []EndpointBinding{{Consumer: EndpointConsumerBrowser, EnvKey: "REMOTE_API_URL"}},
	}
	cfg.VercelDelivery = &VercelDeliveryConfig{DeliveryMode: VercelDeliveryStatic, SourceServiceID: "static"}
	id := r04Register(t, cfg)
	var status atomic.Int32
	status.Store(http.StatusOK)
	_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(int(status.Load()))
	}))
	if _, err := BuildService(id, "static", 1); err == nil {
		t.Fatal("public build accepted an unverified external endpoint")
	}
	if _, err := checkPublicBackend(context.Background(), id, 1, network); err != nil {
		t.Fatal(err)
	}
	built := r04Build(t, id, "static", 1)
	if built.Status != string(operations.StatusSucceeded) || built.ArtifactID == "" {
		t.Fatalf("verified public build failed: %+v", built)
	}
	before, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(before.Builds["static"].EndpointSnapshot, "https://api.example.com/v1") || !strings.Contains(before.Builds["static"].EndpointSnapshot, "REMOTE_API_URL") {
		t.Fatal("build lost its public destination binding")
	}
	status.Store(http.StatusServiceUnavailable)
	if _, err := checkPublicBackend(context.Background(), id, 1, network); err == nil {
		t.Fatal("failed public endpoint remained verified")
	}
	status.Store(http.StatusOK)
	if _, err := checkPublicBackend(context.Background(), id, 1, network); err != nil {
		t.Fatal(err)
	}
	after, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if after.ConfigRevision != before.ConfigRevision || after.EndpointGeneration == before.EndpointGeneration || after.Builds["static"] != before.Builds["static"] {
		t.Fatal("public health transition changed saved config/build instead of endpoint generation")
	}
	if _, err := StartPreview(t.Context(), id, "static", 1); err == nil || !strings.Contains(err.Error(), "current successful build") {
		t.Fatalf("old public-bound artifact was accepted after endpoint invalidation: %v", err)
	}
}
