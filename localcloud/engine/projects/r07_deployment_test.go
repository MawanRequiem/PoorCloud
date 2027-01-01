package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"localcloud/engine/vercel"
)

func setVerifiedExternalEndpoint(t *testing.T, id, endpointURL string) {
	t.Helper()
	if err := changeProject(id, func(p *Project) error {
		p.Config.BackendEndpoint = &BackendEndpointConfig{
			Mode:        EndpointModeExternal,
			EndpointURL: endpointURL,
		}
		return nil
	}); err != nil {
		t.Fatalf("failed configuring backend endpoint: %v", err)
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	p := registry.projects[id]
	if p == nil {
		t.Fatalf("project not found: %s", id)
	}
	p.EndpointGeneration = 1
	p.PublicationGeneration = 1
	p.PublicHealth = PublicBackendHealth{
		Status: "healthy",
		URL:    endpointURL,
	}
	p.BackendEndpointURL = endpointURL
}

func TestR07FirstDeploymentWorkflow(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r07-first"), testConfig(3201, 512))
	if err != nil {
		t.Fatalf("RegisterProject failed: %v", err)
	}

	// Configure project with frontend connection
	fConfig := &FrontendConfig{
		ConnectionID: "conn_test",
		ProjectID:    "prj_test_123",
		TeamID:       "team_test_123",
		Target:       FrontendTargetPreview,
		Branch:       "feature/r07",
		EnvKey:       "VITE_API_URL",
		RequestMode:  FrontendRequestModeServer,
	}
	if err := SetProjectFrontend(id, fConfig); err != nil {
		t.Fatalf("SetProjectFrontend failed: %v", err)
	}

	setVerifiedExternalEndpoint(t, id, "https://8.8.8.8/api")

	var (
		providerMutations atomic.Int32
		createCalls       atomic.Int32
		savedEnvs         = make([]vercel.VercelEnvVar, 0)
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v9/projects/"):
			// Return project with GitHub link
			fmt.Fprint(w, `{
				"id": "prj_test_123",
				"name": "r07-frontend-app",
				"link": {
					"type": "github",
					"repo": "user/r07-app",
					"repoId": 987654321,
					"org": "user",
					"productionBranch": "main"
				}
			}`)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v10/projects") && strings.HasSuffix(r.URL.Path, "/env"):
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"envs": savedEnvs})
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v9/projects") && strings.HasSuffix(r.URL.Path, "/env"):
			providerMutations.Add(1)
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			savedEnvs = append(savedEnvs, vercel.VercelEnvVar{
				ID:        "env_new_123",
				Key:       fmt.Sprint(body["key"]),
				Value:     fmt.Sprint(body["value"]),
				Target:    []string{"preview"},
				GitBranch: "feature/r07",
			})
			fmt.Fprintf(w, `{
				"id": "env_new_123",
				"key": "%s",
				"value": "%s",
				"type": "plain",
				"target": ["preview"],
				"gitBranch": "feature/r07"
			}`, body["key"], body["value"])
		case r.Method == "POST" && r.URL.Path == "/v13/deployments":
			providerMutations.Add(1)
			createCalls.Add(1)
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			meta, _ := body["meta"].(map[string]interface{})
			if meta["localcloud_app_id"] != id {
				t.Errorf("expected localcloud_app_id %s, got %v", id, meta["localcloud_app_id"])
			}
			if meta["localcloud_op_id"] == "" {
				t.Error("expected non-empty localcloud_op_id")
			}
			fmt.Fprint(w, `{
				"id": "dpl_r07_12345",
				"url": "r07-app-preview.vercel.app",
				"readyState": "READY"
			}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := vercel.NewVercelClient(server.URL, server.Client())
	secretResolver := func(service, account string) (string, error) {
		return "secret_vercel_token_xyz", nil
	}

	// 1. Prepare deployment (read-only)
	prep, err := PrepareVercelDeployment(context.Background(), id, 0, secretResolver, client)
	if err != nil {
		t.Fatalf("PrepareVercelDeployment failed: %v", err)
	}

	if prep.PreparationID == "" {
		t.Fatal("expected non-empty preparation ID")
	}
	if prep.ProviderProjectName != "r07-frontend-app" {
		t.Fatalf("unexpected provider project name: %s", prep.ProviderProjectName)
	}
	if len(prep.EnvChanges) != 1 || prep.EnvChanges[0].Action != vercel.EnvChangeCreate {
		t.Fatalf("expected 1 create action, got: %+v", prep.EnvChanges)
	}
	if providerMutations.Load() != 0 {
		t.Fatalf("expected 0 provider mutations during prepare, got %d", providerMutations.Load())
	}

	// 2. Deploy frontend consuming preparation
	res, err := DeployFrontend(context.Background(), id, prep.PreparationID, secretResolver, client)
	if err != nil {
		t.Fatalf("DeployFrontend failed: %v", err)
	}

	if res.DeploymentID != "dpl_r07_12345" {
		t.Fatalf("unexpected deployment ID: %s", res.DeploymentID)
	}
	if res.DeploymentURL != "r07-app-preview.vercel.app" {
		t.Fatalf("unexpected deployment URL: %s", res.DeploymentURL)
	}
	if res.Status != "READY" {
		t.Fatalf("unexpected status: %s", res.Status)
	}
	if createCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 create deployment call, got %d", createCalls.Load())
	}

	// Verify project status updated
	snap, _ := SnapshotProject(id)
	if snap.Deployment == nil || snap.Deployment.DeploymentID != "dpl_r07_12345" {
		t.Fatalf("persisted deployment does not match: %+v", snap.Deployment)
	}
	if snap.Deployment.Status != "deployed" {
		t.Fatalf("expected deployed status, got: %s", snap.Deployment.Status)
	}
}

func TestR07ReReadConflictFailsWithPreparationStale(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r07-conflict"), testConfig(3202, 512))
	if err != nil {
		t.Fatal(err)
	}
	fConfig := &FrontendConfig{
		ConnectionID: "conn_test",
		ProjectID:    "prj_test_conflict",
		Target:       FrontendTargetPreview,
		Branch:       "feature/branch",
		EnvKey:       "VITE_API_URL",
	}
	if err := SetProjectFrontend(id, fConfig); err != nil {
		t.Fatal(err)
	}
	setVerifiedExternalEndpoint(t, id, "https://8.8.8.8/api")

	var remoteRepoID atomic.Int64
	remoteRepoID.Store(100)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/v9/projects/"):
			fmt.Fprintf(w, `{
				"id": "prj_test_conflict",
				"name": "conflict-app",
				"link": {
					"type": "github",
					"repo": "user/conflict",
					"repoId": %d
				}
			}`, remoteRepoID.Load())
		case strings.HasSuffix(r.URL.Path, "/env"):
			fmt.Fprint(w, `{"envs": []}`)
		case r.URL.Path == "/v13/deployments":
			t.Fatal("mutation must not be reached when re-read conflicts")
		}
	}))
	defer server.Close()

	client := vercel.NewVercelClient(server.URL, server.Client())
	secretResolver := func(service, account string) (string, error) { return "tok", nil }

	prep, err := PrepareVercelDeployment(context.Background(), id, 0, secretResolver, client)
	if err != nil {
		t.Fatal(err)
	}

	// Change remote repo ID before DeployFrontend
	remoteRepoID.Store(200)

	_, err = DeployFrontend(context.Background(), id, prep.PreparationID, secretResolver, client)
	if err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("expected preparation_stale error, got: %v", err)
	}
}

func TestR07DeploymentCreationLostResponseYieldsUnknown(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r07-lost"), testConfig(3203, 512))
	if err != nil {
		t.Fatal(err)
	}
	fConfig := &FrontendConfig{
		ConnectionID: "conn_test",
		ProjectID:    "prj_test_lost",
		Target:       FrontendTargetPreview,
		Branch:       "feature/lost",
		EnvKey:       "VITE_API_URL",
	}
	if err := SetProjectFrontend(id, fConfig); err != nil {
		t.Fatal(err)
	}
	setVerifiedExternalEndpoint(t, id, "https://8.8.8.8/api")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/v9/projects/") && !strings.HasSuffix(r.URL.Path, "/env"):
			fmt.Fprint(w, `{
				"id": "prj_test_lost",
				"name": "lost-app",
				"link": {"type": "github", "repo": "u/lost", "repoId": 1234}
			}`)
		case strings.HasSuffix(r.URL.Path, "/env"):
			fmt.Fprint(w, `{
				"envs": [
					{
						"id": "env_1",
						"key": "VITE_API_URL",
						"value": "https://8.8.8.8/api",
						"target": ["preview"],
						"gitBranch": "feature/lost"
					}
				]
			}`)
		case r.URL.Path == "/v13/deployments":
			// Simulate 504 gateway timeout / lost response
			http.Error(w, `{"error": {"code": "gateway_timeout", "message": "gateway timeout"}}`, http.StatusGatewayTimeout)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := vercel.NewVercelClient(server.URL, server.Client())
	secretResolver := func(service, account string) (string, error) { return "tok", nil }

	prep, err := PrepareVercelDeployment(context.Background(), id, 0, secretResolver, client)
	if err != nil {
		t.Fatal(err)
	}

	_, err = DeployFrontend(context.Background(), id, prep.PreparationID, secretResolver, client)
	if err == nil {
		t.Fatal("expected creation error")
	}

	snap, _ := SnapshotProject(id)
	if snap.Deployment == nil {
		t.Fatal("expected deployment journal to be retained")
	}
	if snap.Deployment.Status != "unknown" {
		t.Fatalf("expected status unknown after timeout, got: %s", snap.Deployment.Status)
	}
	if snap.Deployment.DeploymentID != "" {
		t.Fatalf("expected empty deployment ID, got: %s", snap.Deployment.DeploymentID)
	}
}

func TestR07RecoveryWorkflow(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r07-rec"), testConfig(3204, 512))
	if err != nil {
		t.Fatal(err)
	}
	fConfig := &FrontendConfig{
		ConnectionID: "conn_test",
		ProjectID:    "prj_test_rec",
		TeamID:       "team_rec",
		Target:       FrontendTargetPreview,
		Branch:       "feature/rec",
		EnvKey:       "VITE_API_URL",
	}
	if err := SetProjectFrontend(id, fConfig); err != nil {
		t.Fatal(err)
	}

	pBefore, _ := SnapshotProject(id)
	targetOpID := "op_rec_target_789"
	_ = changeProject(id, func(p *Project) error {
		p.Deployment = &FrontendDeployment{
			OperationID:    targetOpID,
			CreatedAt:      time.Unix(1700000000, 0).UTC().Format(time.RFC3339),
			SourceIdentity: `{"type":"github","repoId":"5678","ref":"feature/rec"}`,
			ConfigRevision: pBefore.ConfigRevision,
			TeamID:         "team_rec",
			ProjectID:      "prj_test_rec",
			Status:         "unknown",
			Phase:          "creating",
		}
		return nil
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/v9/projects/") && !strings.HasSuffix(r.URL.Path, "/env"):
			fmt.Fprint(w, `{
				"id": "prj_test_rec",
				"name": "rec-app",
				"link": {"type": "github", "repo": "u/rec", "repoId": 5678}
			}`)
		case r.URL.Path == "/v6/deployments":
			fmt.Fprintf(w, `{
				"deployments": [
					{
						"id": "dpl_recovered_999",
						"url": "recovered-preview.vercel.app",
						"readyState": "READY",
						"target": "preview",
						"meta": {
							"localcloud_op_id": "%s",
							"localcloud_app_id": "%s",
							"githubCommitRef": "feature/rec"
						}
					}
				],
				"pagination": {"count": 1}
			}`, targetOpID, id)
		case r.URL.Path == "/v13/deployments/dpl_recovered_999":
			fmt.Fprintf(w, `{"id":"dpl_recovered_999","projectId":"prj_test_rec","createdAt":1700000000000,"url":"recovered-preview.vercel.app","readyState":"READY","target":"preview","gitSource":{"type":"github","repoId":5678,"ref":"feature/rec"},"meta":{"localcloud_op_id":%q,"localcloud_app_id":%q}}`, targetOpID, id)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := vercel.NewVercelClient(server.URL, server.Client())
	secretResolver := func(service, account string) (string, error) { return "tok", nil }

	recovered, err := RecoverFrontendDeployment(context.Background(), id, targetOpID, secretResolver, client)
	if err != nil {
		t.Fatalf("RecoverFrontendDeployment failed: %v", err)
	}

	if recovered.DeploymentID != "dpl_recovered_999" {
		t.Fatalf("unexpected recovered deployment ID: %s", recovered.DeploymentID)
	}
	if recovered.Status != "deployed" {
		t.Fatalf("unexpected status: %s", recovered.Status)
	}

	// Verify recovery fails if team changes
	_ = changeProject(id, func(p *Project) error {
		p.Config.Frontend.TeamID = "different_team"
		return nil
	})
	_, err = RecoverFrontendDeployment(context.Background(), id, targetOpID, secretResolver, client)
	if err == nil || !strings.Contains(err.Error(), "provider team changed") {
		t.Fatalf("expected error on team mismatch, got: %v", err)
	}
}

func TestR07UserExplicitNewDeploymentAfterUnknown(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r07-dup"), testConfig(3205, 512))
	if err != nil {
		t.Fatal(err)
	}
	if err := SetProjectFrontend(id, &FrontendConfig{
		ConnectionID: "conn_test",
		ProjectID:    "prj_test_dup",
		Target:       FrontendTargetPreview,
		Branch:       "main",
		EnvKey:       "VITE_API_URL",
	}); err != nil {
		t.Fatal(err)
	}
	setVerifiedExternalEndpoint(t, id, "https://8.8.8.8/api")

	_ = changeProject(id, func(p *Project) error {
		p.Deployment = &FrontendDeployment{
			OperationID: "unresolved_op_old",
			Status:      "unknown",
			Phase:       "creating",
		}
		return nil
	})

	// Normal BeginFrontendDeployment fails because outcome is unknown
	_, err = BeginFrontendDeployment(id)
	if err == nil {
		t.Fatal("expected BeginFrontendDeployment to fail on unknown outcome")
	}

	// Deliberate new deployment with forceNew=true succeeds and preserves prior operation ID
	newDep, err := BeginFrontendDeploymentExplicit(id, true)
	if err != nil {
		t.Fatalf("BeginFrontendDeploymentExplicit failed: %v", err)
	}
	if newDep.OperationID == "unresolved_op_old" {
		t.Fatal("expected new operation ID")
	}
	if newDep.PriorUnresolvedOpID != "unresolved_op_old" {
		t.Fatalf("expected PriorUnresolvedOpID to be unresolved_op_old, got %s", newDep.PriorUnresolvedOpID)
	}
	if !strings.Contains(newDep.Error, "duplicate deployment may exist") {
		t.Fatalf("expected duplicate warning in Error, got: %s", newDep.Error)
	}
}

func TestR07StartupConvertsCreatingWithoutIDToUnknown(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r07-startup"), testConfig(3206, 512))
	if err != nil {
		t.Fatal(err)
	}
	if err := SetProjectFrontend(id, &FrontendConfig{
		ConnectionID: "conn_test",
		ProjectID:    "prj_test_startup",
		Target:       FrontendTargetPreview,
		Branch:       "main",
		EnvKey:       "VITE_API_URL",
	}); err != nil {
		t.Fatalf("SetProjectFrontend failed: %v", err)
	}

	pBefore, _ := SnapshotProject(id)

	// Simulate durable creating record without deployment ID
	if err := changeProject(id, func(p *Project) error {
		p.Deployment = &FrontendDeployment{
			OperationID:    "startup_op_1",
			ConfigRevision: pBefore.ConfigRevision,
			Phase:          "creating",
			Status:         "syncing",
		}
		return nil
	}); err != nil {
		t.Fatalf("changeProject failed: %v", err)
	}

	// Reset and reload persisted state
	ResetForTesting(dir)
	if err := LoadPersisted(); err != nil {
		t.Fatalf("LoadPersisted failed: %v", err)
	}

	snap, _ := SnapshotProject(id)
	if snap == nil || snap.Deployment == nil {
		t.Fatal("expected restored project and deployment")
	}
	if snap.Deployment.Status != "unknown" {
		t.Fatalf("expected status unknown on startup, got: %s", snap.Deployment.Status)
	}
}

func TestR07PersistenceFailureBlocksProviderCalls(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r07-persist-fail"), testConfig(3207, 512))
	if err != nil {
		t.Fatal(err)
	}
	if err := SetProjectFrontend(id, &FrontendConfig{
		ConnectionID: "conn_test",
		ProjectID:    "prj_test_pf",
		Target:       FrontendTargetPreview,
		Branch:       "main",
		EnvKey:       "VITE_API_URL",
	}); err != nil {
		t.Fatal(err)
	}
	setVerifiedExternalEndpoint(t, id, "https://8.8.8.8/api")

	var providerCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/v9/projects/") && !strings.HasSuffix(r.URL.Path, "/env"):
			fmt.Fprint(w, `{"id":"prj_test_pf","name":"pf-app","link":{"type":"github","repo":"u/pf","repoId":100}}`)
		case strings.HasSuffix(r.URL.Path, "/env"):
			fmt.Fprint(w, `{"envs":[]}`)
		default:
			t.Errorf("unexpected provider call: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := vercel.NewVercelClient(server.URL, server.Client())
	secretResolver := func(service, account string) (string, error) { return "tok", nil }

	prep, err := PrepareVercelDeployment(context.Background(), id, 0, secretResolver, client)
	if err != nil {
		t.Fatal(err)
	}

	// Reset provider call counter before Deploy
	providerCalls.Store(0)

	// Corrupt persistence target so BeginFrontendDeployment inside DeployFrontend fails to persist
	jsonPath := filepath.Join(dir, "projects.json")
	_ = os.Remove(jsonPath)
	_ = os.Mkdir(jsonPath, 0700) // directory with same name makes atomic rename/write fail

	_, err = DeployFrontend(context.Background(), id, prep.PreparationID, secretResolver, client)
	if err == nil {
		t.Fatal("expected DeployFrontend to fail when persistence fails")
	}

	if providerCalls.Load() != 0 {
		t.Fatalf("expected 0 provider mutations/reads when persistence fails, got %d", providerCalls.Load())
	}
}

func TestR07FinishStaleOperationCompletionRejected(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r07-stale-finish"), testConfig(3208, 512))
	if err != nil {
		t.Fatal(err)
	}
	if err := SetProjectFrontend(id, &FrontendConfig{
		ConnectionID: "conn_test",
		ProjectID:    "prj_test_stale",
		Target:       FrontendTargetPreview,
		Branch:       "main",
		EnvKey:       "VITE_API_URL",
	}); err != nil {
		t.Fatal(err)
	}
	setVerifiedExternalEndpoint(t, id, "https://8.8.8.8/api")

	opA, err := BeginFrontendDeployment(id)
	if err != nil {
		t.Fatal(err)
	}

	// Start a new explicit operation B
	opB, err := BeginFrontendDeploymentExplicit(id, true)
	if err != nil {
		t.Fatal(err)
	}
	if opA.OperationID == opB.OperationID {
		t.Fatal("expected different operation IDs")
	}

	// Late completion from operation A arrives
	err = FinishFrontendDeployment(id, opA.OperationID, "dpl_stale_a", "stale.vercel.app", "deployed", "")
	if err == nil || !strings.Contains(err.Error(), "superseded") {
		t.Fatalf("expected superseded error for stale operation finish, got: %v", err)
	}

	// Active deployment journal is still operation B
	snap, _ := SnapshotProject(id)
	if snap.Deployment == nil || snap.Deployment.OperationID != opB.OperationID {
		t.Fatalf("expected active deployment to remain opB, got: %+v", snap.Deployment)
	}
}
