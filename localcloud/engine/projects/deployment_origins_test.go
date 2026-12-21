package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"localcloud/engine/gateway"
)

func deploymentOriginFixture(t *testing.T, mode GatewayMode) (string, *gateway.Gateway, string) {
	t.Helper()
	dir := t.TempDir()
	ResetForTesting(dir)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	t.Cleanup(backend.Close)
	backendURL, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	backendPort, err := strconv.Atoi(backendURL.Port())
	if err != nil {
		t.Fatal(err)
	}
	cfg := ProjectConfig{
		Run: testConfig(backendPort, 512), Health: DefaultHealthConfig(),
		Publishing: PublishingConfig{Mode: PublishingModeTemporary, Target: PublicationTargetAPI},
		Services:   []ServiceConfig{v2Service("backend", ServiceRoleBackend, t.TempDir(), backendPort)},
	}
	cfg.Frontend = &FrontendConfig{
		ConnectionID: "origin-connection", ProjectID: "prj_origin", TeamID: "team_origin",
		Target: FrontendTargetPreview, Branch: "preview",
		Bindings: []EndpointBinding{{Consumer: EndpointConsumerBrowser, EnvKey: "PUBLIC_API_URL"}},
	}
	cfg.BackendEndpoint = &BackendEndpointConfig{Mode: EndpointModeTunnel, GatewayMode: mode, APIPrefix: "/api"}
	id, err := RegisterProjectWithConfig(testScan("deployment-origin"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	g, err := gateway.New(gateway.Config{
		Frontend:       http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }),
		Backend:        gateway.BackendTarget{ServiceID: "backend", Address: "127.0.0.1", Port: backendPort},
		AllowedOrigins: []string{"https://configured.example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := g.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	if err := g.SetPublicURLForGeneration(gateway.PublicURLConfig{URL: "https://api.example.com", Scope: "api", Generation: 17}); err != nil {
		t.Fatal(err)
	}
	registry.mu.Lock()
	p := registry.projects[id]
	p.gateway = g
	p.PublicationGeneration = 17
	p.EndpointGeneration = 7
	p.TunnelURL = "https://api.example.com"
	p.TunnelStatus = "CONNECTED"
	p.PublishingStatus = "connected"
	p.PublicHealth = PublicBackendHealth{Status: "healthy", URL: p.TunnelURL}
	p.serviceRuns = map[string]*managedService{"backend": {config: cfg.Services[0], ctx: context.Background(), status: "running", health: "healthy"}}
	registry.mu.Unlock()
	return id, g, dir
}

func originProviderIdentity(deploymentID, host string) ProviderDeploymentIdentity {
	return ProviderDeploymentIdentity{ProjectID: "prj_origin", TeamID: "team_origin", DeploymentID: deploymentID, URL: host}
}

func beginOriginDeployment(t *testing.T, id, deploymentID, host string, approved bool) (*FrontendDeployment, VerifiedDeploymentOrigin) {
	t.Helper()
	d, err := BeginFrontendDeployment(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := SetFrontendDeploymentOriginApproval(id, d.OperationID, d.ConfigRevision, d.PublicationGeneration, approved); err != nil {
		t.Fatal(err)
	}
	if err := FinishFrontendDeployment(id, d.OperationID, deploymentID, host, "syncing", ""); err != nil {
		t.Fatal(err)
	}
	verified, err := VerifyFrontendDeploymentOrigin(context.Background(), id, d.OperationID, d.ConfigRevision, d.PublicationGeneration, originProviderIdentity(deploymentID, host))
	if err != nil {
		t.Fatal(err)
	}
	return d, verified
}

func assertDeploymentOrigin(t *testing.T, g *gateway.Gateway, origin string, allowed bool) {
	t.Helper()
	req, err := http.NewRequest(http.MethodOptions, g.URL()+"/api/items", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "api.example.com"
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", http.MethodGet)
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if allowed && (response.StatusCode != http.StatusNoContent || response.Header.Get("Access-Control-Allow-Origin") != origin) {
		t.Fatalf("origin %s was not admitted: status %d, headers %v", origin, response.StatusCode, response.Header)
	}
	if !allowed && (response.StatusCode != http.StatusForbidden || response.Header.Get("Access-Control-Allow-Origin") != "") {
		t.Fatalf("origin %s was admitted without authority: status %d, headers %v", origin, response.StatusCode, response.Header)
	}
}

func TestDeploymentOriginApprovalPersistsBeforeAdmission(t *testing.T) {
	id, g, dir := deploymentOriginFixture(t, GatewayModeGateway)
	d, verified := beginOriginDeployment(t, id, "dpl_candidate", "candidate.vercel.app", true)
	before, _ := SnapshotProject(id)
	result, err := RegisterVerifiedFrontendDeploymentOrigin(verified)
	if err != nil || !result.Registered || result.Origin != "https://candidate.vercel.app" {
		t.Fatalf("register: %+v %v", result, err)
	}
	assertDeploymentOrigin(t, g, result.Origin, true)
	assertDeploymentOrigin(t, g, "https://configured.example.com", true)
	assertDeploymentOrigin(t, g, "https://unrelated.vercel.app", false)
	data, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved ProjectsEnvelope
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	journal := saved.Projects[0].Deployment
	if !journal.OriginRegistrationApproved || journal.DeploymentOrigin != result.Origin || journal.OperationID != d.OperationID {
		t.Fatalf("origin approval not durable: %+v", journal)
	}
	after, _ := SnapshotProject(id)
	if after.ConfigRevision != before.ConfigRevision || after.Revision != before.Revision {
		t.Fatal("origin registration changed project revision")
	}
}

func TestDeploymentOriginLinkChangeRevokesOnlyDeploymentOrigins(t *testing.T) {
	for _, unlink := range []bool{false, true} {
		t.Run(fmt.Sprintf("unlink=%t", unlink), func(t *testing.T) {
			id, g, _ := deploymentOriginFixture(t, GatewayModeGateway)
			first, verified := beginOriginDeployment(t, id, "dpl_first", "first.vercel.app", true)
			if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err != nil {
				t.Fatal(err)
			}
			if err := FinishFrontendDeployment(id, first.OperationID, "", "", "deployed", ""); err != nil {
				t.Fatal(err)
			}
			_, verified = beginOriginDeployment(t, id, "dpl_candidate", "candidate.vercel.app", true)
			if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err != nil {
				t.Fatal(err)
			}
			before, err := SnapshotProject(id)
			if err != nil {
				t.Fatal(err)
			}
			var replacement *FrontendConfig
			if !unlink {
				replacement = before.Config.Frontend
				replacement.ProjectID = "prj_replacement"
			}
			if err := SetProjectFrontend(id, replacement); err != nil {
				t.Fatal(err)
			}
			assertDeploymentOrigin(t, g, "https://first.vercel.app", false)
			assertDeploymentOrigin(t, g, "https://candidate.vercel.app", false)
			assertDeploymentOrigin(t, g, "https://configured.example.com", true)
			after, err := SnapshotProject(id)
			if err != nil {
				t.Fatal(err)
			}
			if after.TunnelURL != before.TunnelURL || after.PublicationGeneration != before.PublicationGeneration || after.EndpointGeneration != before.EndpointGeneration {
				t.Fatal("changing the frontend link replaced the publication")
			}
		})
	}
}

func TestDeploymentOriginUnapprovedAndDirectRemainUnchanged(t *testing.T) {
	for _, mode := range []GatewayMode{GatewayModeGateway, GatewayModeDirect} {
		t.Run(string(mode), func(t *testing.T) {
			id, g, _ := deploymentOriginFixture(t, mode)
			_, verified := beginOriginDeployment(t, id, "dpl_candidate", "candidate.vercel.app", false)
			result, err := RegisterVerifiedFrontendDeploymentOrigin(verified)
			if err != nil || result.Registered || result.Message == "" || result.Origin != "https://candidate.vercel.app" {
				t.Fatalf("unapproved registration: %+v %v", result, err)
			}
			assertDeploymentOrigin(t, g, result.Origin, false)
			if mode == GatewayModeDirect && !strings.Contains(result.Message, "backend") {
				t.Fatal("direct mode omitted backend-owned CORS action")
			}
		})
	}
}

func TestDeploymentOriginRejectsUnverifiedStaleOrCanceledResults(t *testing.T) {
	for _, failure := range []string{"zero", "project", "team", "deployment", "url", "revision", "generation", "endpoint", "gateway", "operation", "canceled"} {
		t.Run(failure, func(t *testing.T) {
			id, g, _ := deploymentOriginFixture(t, GatewayModeGateway)
			d, verified := beginOriginDeployment(t, id, "dpl_candidate", "candidate.vercel.app", true)
			if failure == "zero" {
				verified = VerifiedDeploymentOrigin{}
			} else if failure == "revision" || failure == "generation" || failure == "endpoint" || failure == "gateway" || failure == "operation" {
				registry.mu.Lock()
				p := registry.projects[id]
				switch failure {
				case "revision":
					p.ConfigRevision++
				case "generation":
					p.PublicationGeneration++
				case "endpoint":
					p.EndpointGeneration++
				case "gateway":
					p.gateway = nil
				case "operation":
					p.Deployment.OperationID = "replacement-operation"
				}
				registry.mu.Unlock()
			} else {
				identity := originProviderIdentity("dpl_candidate", "candidate.vercel.app")
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				switch failure {
				case "project":
					identity.ProjectID = "prj_other"
				case "team":
					identity.TeamID = "team_other"
				case "deployment":
					identity.DeploymentID = "dpl_other"
				case "url":
					identity.URL = "unrelated.vercel.app"
				}
				var err error
				verified, err = VerifyFrontendDeploymentOrigin(ctx, id, d.OperationID, d.ConfigRevision, d.PublicationGeneration, identity)
				if failure == "canceled" {
					if err != nil {
						t.Fatal(err)
					}
					cancel()
				} else {
					if err == nil {
						t.Fatal("mismatched provider evidence accepted")
					}
					return
				}
			}
			if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err == nil {
				t.Fatal("unverified or superseded evidence accepted")
			}
			assertDeploymentOrigin(t, g, "https://candidate.vercel.app", false)
		})
	}
}

func TestDeploymentOriginPersistenceFailureNeverAdmits(t *testing.T) {
	id, g, dir := deploymentOriginFixture(t, GatewayModeGateway)
	_, verified := beginOriginDeployment(t, id, "dpl_candidate", "candidate.vercel.app", true)
	file := filepath.Join(dir, "projects.json")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err == nil {
		t.Fatal("registration ignored persistence failure")
	}
	assertDeploymentOrigin(t, g, "https://candidate.vercel.app", false)
	p, _ := SnapshotProject(id)
	if p.Deployment.DeploymentOrigin != "" {
		t.Fatal("failed durable candidate became visible")
	}
}

func TestDeploymentOriginCandidateFailurePreservesPreviousSuccess(t *testing.T) {
	id, g, _ := deploymentOriginFixture(t, GatewayModeGateway)
	first, verified := beginOriginDeployment(t, id, "dpl_first", "first.vercel.app", true)
	if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err != nil {
		t.Fatal(err)
	}
	if err := FinishFrontendDeployment(id, first.OperationID, "", "", "deployed", ""); err != nil {
		t.Fatal(err)
	}
	second, verified := beginOriginDeployment(t, id, "dpl_second", "second.vercel.app", true)
	if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err != nil {
		t.Fatal(err)
	}
	assertDeploymentOrigin(t, g, "https://first.vercel.app", true)
	assertDeploymentOrigin(t, g, "https://second.vercel.app", true)
	if err := FinishFrontendDeployment(id, second.OperationID, "", "", "failed", "build failed"); err != nil {
		t.Fatal(err)
	}
	assertDeploymentOrigin(t, g, "https://first.vercel.app", true)
	assertDeploymentOrigin(t, g, "https://second.vercel.app", false)
	third, verified := beginOriginDeployment(t, id, "dpl_third", "third.vercel.app", true)
	if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err != nil {
		t.Fatal(err)
	}
	if err := FinishFrontendDeployment(id, third.OperationID, "", "", "deployed", ""); err != nil {
		t.Fatal(err)
	}
	assertDeploymentOrigin(t, g, "https://first.vercel.app", false)
	assertDeploymentOrigin(t, g, "https://second.vercel.app", false)
	assertDeploymentOrigin(t, g, "https://third.vercel.app", true)
}

func TestDeploymentOriginUnapprovedSuccessRetiresPreviousOrigin(t *testing.T) {
	id, g, _ := deploymentOriginFixture(t, GatewayModeGateway)
	first, verified := beginOriginDeployment(t, id, "dpl_first", "first.vercel.app", true)
	if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err != nil {
		t.Fatal(err)
	}
	if err := FinishFrontendDeployment(id, first.OperationID, "", "", "deployed", ""); err != nil {
		t.Fatal(err)
	}
	second, verified := beginOriginDeployment(t, id, "dpl_second", "second.vercel.app", false)
	if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err != nil {
		t.Fatal(err)
	}
	assertDeploymentOrigin(t, g, "https://first.vercel.app", true)
	assertDeploymentOrigin(t, g, "https://second.vercel.app", false)
	if err := FinishFrontendDeployment(id, second.OperationID, "", "", "deployed", ""); err != nil {
		t.Fatal(err)
	}
	assertDeploymentOrigin(t, g, "https://first.vercel.app", false)
	assertDeploymentOrigin(t, g, "https://second.vercel.app", false)
	assertDeploymentOrigin(t, g, "https://configured.example.com", true)
}

func TestDeploymentOriginCancellationRequiresFreshValidation(t *testing.T) {
	id, g, _ := deploymentOriginFixture(t, GatewayModeGateway)
	d, verified := beginOriginDeployment(t, id, "dpl_candidate", "candidate.vercel.app", true)
	if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err != nil {
		t.Fatal(err)
	}
	if err := FinishFrontendDeployment(id, d.OperationID, "", "", "unknown", "checking stopped"); err != nil {
		t.Fatal(err)
	}
	if !RemoveFrontendDeploymentOrigin(id, d.OperationID, d.PublicationGeneration) {
		t.Fatal("canceled candidate origin was not removed")
	}
	assertDeploymentOrigin(t, g, "https://candidate.vercel.app", false)
	if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err == nil {
		t.Fatal("a consumed provider validation reattached a canceled candidate")
	}
	p, _ := SnapshotProject(id)
	if p.Deployment.Status != "unknown" || !p.Deployment.OriginRegistrationApproved || p.Deployment.DeploymentOrigin != "https://candidate.vercel.app" {
		t.Fatal("local cancellation erased remote recovery information")
	}
}

func TestDeploymentOriginCannotInferOrAddApprovalAfterCreation(t *testing.T) {
	id, g, _ := deploymentOriginFixture(t, GatewayModeGateway)
	d, verified := beginOriginDeployment(t, id, "dpl_candidate", "candidate.vercel.app", false)
	if err := SetFrontendDeploymentOriginApproval(id, d.OperationID, d.ConfigRevision, d.PublicationGeneration, true); err == nil {
		t.Fatal("provider result bypassed preparation approval")
	}
	result, err := RegisterVerifiedFrontendDeploymentOrigin(verified)
	if err != nil || result.Registered {
		t.Fatalf("unapproved result: %+v %v", result, err)
	}
	assertDeploymentOrigin(t, g, "https://candidate.vercel.app", false)
}

func TestDeploymentOriginRestartRequiresFreshProviderIdentity(t *testing.T) {
	id, oldGateway, dir := deploymentOriginFixture(t, GatewayModeGateway)
	first, verified := beginOriginDeployment(t, id, "dpl_first", "first.vercel.app", true)
	if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err != nil {
		t.Fatal(err)
	}
	if err := FinishFrontendDeployment(id, first.OperationID, "", "", "deployed", ""); err != nil {
		t.Fatal(err)
	}
	second, verified := beginOriginDeployment(t, id, "dpl_second", "second.vercel.app", true)
	if _, err := RegisterVerifiedFrontendDeploymentOrigin(verified); err != nil {
		t.Fatal(err)
	}
	beforeRestart, err := VerifyFrontendDeploymentOrigin(context.Background(), id, second.OperationID, second.ConfigRevision, second.PublicationGeneration, originProviderIdentity("dpl_second", "second.vercel.app"))
	if err != nil {
		t.Fatal(err)
	}
	if !oldGateway.RevokePublicURL(second.PublicationGeneration) {
		t.Fatal("old publication was not revoked")
	}
	ResetForTesting(dir)
	if err := LoadPersisted(); err != nil {
		t.Fatal(err)
	}
	loaded, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.gateway != nil || loaded.Deployment.PreviousSuccessfulOrigin == nil || !loaded.Deployment.OriginRegistrationApproved {
		t.Fatal("restart lost journal ownership or restored a runtime gateway")
	}
	loaded.Deployment.PreviousSuccessfulOrigin.Origin = "https://forged.vercel.app"
	unchanged, _ := SnapshotProject(id)
	if unchanged.Deployment.PreviousSuccessfulOrigin.Origin != "https://first.vercel.app" {
		t.Fatal("snapshot mutated the retained origin journal")
	}
	g, err := gateway.New(gateway.Config{Backend: gateway.BackendTarget{
		ServiceID: "backend", Address: "127.0.0.1", Port: loaded.Config.Services[0].Port,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := g.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	if err := g.SetPublicURLForGeneration(gateway.PublicURLConfig{URL: "https://api.example.com", Scope: "api", Generation: second.PublicationGeneration}); err != nil {
		t.Fatal(err)
	}
	registry.mu.Lock()
	p := registry.projects[id]
	p.gateway = g
	p.PublicationGeneration = second.PublicationGeneration
	p.EndpointGeneration = second.EndpointGeneration
	registry.mu.Unlock()
	assertDeploymentOrigin(t, g, "https://first.vercel.app", false)
	assertDeploymentOrigin(t, g, "https://second.vercel.app", false)
	if _, err := RegisterVerifiedFrontendDeploymentOrigin(beforeRestart); err == nil {
		t.Fatal("provider verification from the old registry restored an origin")
	}
	for _, identity := range []ProviderDeploymentIdentity{
		originProviderIdentity("dpl_first", "first.vercel.app"),
		originProviderIdentity("dpl_second", "second.vercel.app"),
	} {
		fresh, err := VerifyFrontendDeploymentOrigin(context.Background(), id, second.OperationID, second.ConfigRevision, second.PublicationGeneration, identity)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := RegisterVerifiedFrontendDeploymentOrigin(fresh); err != nil {
			t.Fatal(err)
		}
	}
	assertDeploymentOrigin(t, g, "https://first.vercel.app", true)
	assertDeploymentOrigin(t, g, "https://second.vercel.app", true)
}

func TestDeploymentOriginRejectsMalformedProviderURLs(t *testing.T) {
	for _, value := range []string{"", "http://candidate.vercel.app", "https://candidate.vercel.app/path", "https://candidate.vercel.app?", "https://candidate.vercel.app#", "https://user@candidate.vercel.app", "https://*.vercel.app", "https://127.0.0.1", "https://candidate.vercel.app.attacker.com", "https://candidate.vercel.app:8443", "https://candidate.vercel.app\\evil", "https://candidate.vercel.app\n"} {
		t.Run(value, func(t *testing.T) {
			if _, err := deploymentOrigin(value); err == nil {
				t.Fatalf("unsafe deployment URL accepted: %q", value)
			}
		})
	}
}
