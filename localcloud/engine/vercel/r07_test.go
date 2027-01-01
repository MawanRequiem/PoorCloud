package vercel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestListProjectsPaginated(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != "GET" || r.URL.Path != "/v9/projects" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("teamId") != "team_123" {
			t.Fatalf("unexpected teamId: %s", r.URL.Query().Get("teamId"))
		}
		if r.URL.Query().Get("limit") != "15" {
			t.Fatalf("unexpected limit: %s", r.URL.Query().Get("limit"))
		}
		if r.URL.Query().Get("until") != "1600000000" {
			t.Fatalf("unexpected until: %s", r.URL.Query().Get("until"))
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
			"projects": [
				{"id": "prj_1", "name": "web-app"},
				{"id": "prj_2", "name": "api-docs"}
			],
			"pagination": {
				"count": 2,
				"next": 1600000000,
				"prev": 1500000000
			}
		}`)
	}))
	defer server.Close()

	client := NewVercelClient(server.URL, server.Client())
	res, err := client.ListProjects(context.Background(), "test-token", "team_123", 15, 1600000000, 0)
	if err != nil {
		t.Fatalf("ListProjects failed: %v", err)
	}
	if !called {
		t.Fatal("server was not called")
	}
	if len(res.Projects) != 2 || res.Projects[0].Name != "web-app" {
		t.Fatalf("unexpected projects: %+v", res.Projects)
	}
	if res.Pagination.Count != 2 || res.Pagination.Next != 1600000000 {
		t.Fatalf("unexpected pagination: %+v", res.Pagination)
	}
}

func TestGitSourceVariantsLosslessAndStrictSeparation(t *testing.T) {
	// 1. GitHub variant with large 64-bit ID
	ghLink := &VercelProjectLink{
		Type:             "github",
		RepoID:           json.RawMessage(`9007199254740993`),
		ProductionBranch: "main",
	}
	ghSrc, err := GitSourceFromLink(ghLink, "preview-branch")
	if err != nil {
		t.Fatalf("github link error: %v", err)
	}
	if ghSrc.Type != "github" || ghSrc.RepoID != "9007199254740993" || ghSrc.Ref != "preview-branch" {
		t.Fatalf("unexpected github source: %+v", ghSrc)
	}
	ghData, err := json.Marshal(ghSrc)
	if err != nil {
		t.Fatal(err)
	}
	ghMap := make(map[string]interface{})
	_ = json.Unmarshal(ghData, &ghMap)
	if ghMap["repoId"] != "9007199254740993" || ghMap["projectId"] != nil || ghMap["repoUuid"] != nil {
		t.Fatalf("github serialized invalid fields: %s", string(ghData))
	}

	// 2. GitLab variant
	glLink := &VercelProjectLink{
		Type:             "gitlab",
		ProjectID:        json.RawMessage(`9876543210123`),
		ProductionBranch: "main",
	}
	glSrc, err := GitSourceFromLink(glLink, "feature/gl")
	if err != nil {
		t.Fatalf("gitlab link error: %v", err)
	}
	if glSrc.Type != "gitlab" || glSrc.ProjectID != "9876543210123" || glSrc.Ref != "feature/gl" {
		t.Fatalf("unexpected gitlab source: %+v", glSrc)
	}
	glData, err := json.Marshal(glSrc)
	if err != nil {
		t.Fatal(err)
	}
	glMap := make(map[string]interface{})
	_ = json.Unmarshal(glData, &glMap)
	if glMap["projectId"] != "9876543210123" || glMap["repoId"] != nil || glMap["repoUuid"] != nil {
		t.Fatalf("gitlab must NOT reuse repoId: %s", string(glData))
	}

	// 3. Bitbucket variant with UUID
	bbLink := &VercelProjectLink{
		Type:             "bitbucket",
		UUID:             "{12345678-1234-1234-1234-123456789abc}",
		WorkspaceUUID:    "{workspace-uuid}",
		ProductionBranch: "master",
	}
	bbSrc, err := GitSourceFromLink(bbLink, "")
	if err != nil {
		t.Fatalf("bitbucket link error: %v", err)
	}
	if bbSrc.Type != "bitbucket" || bbSrc.RepoUUID != "{12345678-1234-1234-1234-123456789abc}" || bbSrc.Ref != "master" {
		t.Fatalf("unexpected bitbucket source: %+v", bbSrc)
	}
	bbData, err := json.Marshal(bbSrc)
	if err != nil {
		t.Fatal(err)
	}
	bbMap := make(map[string]interface{})
	_ = json.Unmarshal(bbData, &bbMap)
	if bbMap["repoUuid"] == nil || bbMap["repoId"] != nil || bbMap["projectId"] != nil {
		t.Fatalf("bitbucket must NOT reuse repoId or projectId: %s", string(bbData))
	}

	// 4. Unsupported link variant produces field error
	unsupportedLink := &VercelProjectLink{Type: "custom-git"}
	_, err = GitSourceFromLink(unsupportedLink, "main")
	if err == nil {
		t.Fatal("expected unsupported link to fail")
	}
	if !strings.Contains(err.Error(), "unsupported provider") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestPrepareVercelGitDeploymentContract(t *testing.T) {
	reads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "GET" {
			t.Fatalf("read-only preparation must NEVER perform mutations, got %s", r.Method)
		}
		reads++
		switch r.URL.Path {
		case "/v9/projects/prj_test":
			fmt.Fprint(w, `{
				"id": "prj_test",
				"name": "my-frontend",
				"link": {
					"type": "github",
					"repoId": 12345678,
					"productionBranch": "main"
				}
			}`)
		case "/v10/projects/prj_test/env":
			fmt.Fprint(w, `{
				"envs": [
					{
						"id": "env_1",
						"key": "VITE_API_URL",
						"value": "https://api.example.com/v1",
						"target": ["preview"],
						"gitBranch": "feat-prep"
					}
				]
			}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewVercelClient(server.URL, server.Client())
	// Stub DNS resolver to allow public address
	client.lookupIP = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}

	// 1. Loopback rejected without contacting provider
	_, _, err := PrepareVercelGitDeployment(context.Background(), client, PrepareGitOptions{
		Token:             "tok",
		LocalProjectID:    "local_1",
		ProjectRevision:   1,
		ProviderProjectID: "prj_test",
		Target:            "preview",
		Branch:            "feat-prep",
		PublicEndpoint:    "http://127.0.0.1:3000",
		EnvKey:            "VITE_API_URL",
	})
	if err == nil {
		t.Fatal("expected loopback endpoint to be rejected")
	}
	if reads != 0 {
		t.Fatalf("expected 0 provider calls for loopback, got %d", reads)
	}

	// 2. Valid preparation
	prep, snap, err := PrepareVercelGitDeployment(context.Background(), client, PrepareGitOptions{
		Token:             "secret-tok",
		LocalProjectID:    "local_1",
		ProjectRevision:   2,
		ProviderProjectID: "prj_test",
		ProviderTeamID:    "team_test",
		Target:            "preview",
		Branch:            "feat-prep",
		PublicEndpoint:    "https://api.example.com/v1",
		EnvKey:            "VITE_API_URL",
	})
	if err != nil {
		t.Fatalf("PrepareVercelGitDeployment failed: %v", err)
	}
	if snap == nil {
		t.Fatal("expected non-nil snap")
	}
	if reads != 2 {
		t.Fatalf("expected exactly 2 read calls, got %d", reads)
	}

	// Redaction check: prep must NOT contain token
	prepBytes, _ := json.Marshal(prep)
	if strings.Contains(string(prepBytes), "secret-tok") {
		t.Fatal("preparation must never expose credentials or secret tokens")
	}
	if prep.ProviderProjectName != "my-frontend" || prep.Target != "preview" || prep.Branch != "feat-prep" {
		t.Fatalf("unexpected preparation content: %+v", prep)
	}
	if len(prep.EnvChanges) != 1 || prep.EnvChanges[0].Action != EnvChangeMatch {
		t.Fatalf("expected EnvChangeMatch, got: %+v", prep.EnvChanges)
	}

	// Verification of engine-side cache and consumption
	consumed, err := ConsumePreparation("local_1", prep.PreparationID)
	if err != nil {
		t.Fatalf("ConsumePreparation failed: %v", err)
	}
	if consumed.Token != "secret-tok" {
		t.Fatal("snapshot missing token")
	}

	// Consumed once: second consumption must fail
	_, err = ConsumePreparation("local_1", prep.PreparationID)
	if err == nil {
		t.Fatal("expected second ConsumePreparation to fail")
	}
}

func TestReconcileRemoteDeployment(t *testing.T) {
	for _, scenario := range []string{"success", "ambiguous", "empty", "missing_ref", "wrong_repo", "wrong_project", "outside_window", "pagination_limit", "pagination_cycle", "wrong_target", "static", "static_wrong_artifact", "gitlab", "bitbucket", "missing_time"} {
		t.Run(scenario, func(t *testing.T) {
			created := time.Unix(1700000000, 0).UTC()
			source := GitSource{Type: "github", RepoID: "9007199254740993", Ref: "feature"}
			if scenario == "gitlab" {
				source = GitSource{Type: "gitlab", ProjectID: "9007199254740993", Ref: "feature"}
			}
			if scenario == "bitbucket" {
				source = GitSource{Type: "bitbucket", RepoUUID: "{repo}", WorkspaceUUID: "{workspace}", Ref: "feature"}
			}
			opts := ReconcileOptions{Token: "tok", ProviderProjectID: "prj", ProviderTeamID: "team", OperationID: "op", LocalProjectID: "app", Target: "preview", Branch: "feature", Source: source, CreatedAt: created}
			if strings.HasPrefix(scenario, "static") {
				opts.Source = GitSource{}
				opts.Branch = ""
				opts.ArtifactID = "artifact"
			}
			if scenario == "missing_time" {
				opts.CreatedAt = time.Time{}
			}
			requests, pages := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				if r.Method != http.MethodGet || r.URL.Query().Get("teamId") != "team" {
					t.Error("recovery must use scoped reads")
				}
				meta := map[string]string{"localcloud_op_id": "op", "localcloud_app_id": "app", "localcloud_artifact_id": "artifact"}
				if r.URL.Path == "/v6/deployments" {
					pages++
					if r.URL.Query().Get("projectId") != "prj" || r.URL.Query().Get("since") != fmt.Sprint(created.Add(-5*time.Minute).UnixMilli()) {
						t.Error("missing project/time scope")
					}
					deployments := []map[string]interface{}{}
					if scenario != "empty" && pages == 1 {
						deployments = append(deployments, map[string]interface{}{"uid": "dpl", "meta": meta})
					}
					if scenario == "ambiguous" {
						deployments = append(deployments, map[string]interface{}{"uid": "dpl2", "meta": meta})
					}
					next := int64(0)
					if scenario == "pagination_limit" {
						next = created.Add(10*time.Minute).UnixMilli() - int64(pages)
						if pages > 1 {
							deployments = append(deployments, map[string]interface{}{"uid": "unrelated"})
						}
					}
					if scenario == "pagination_cycle" {
						next = created.Add(15 * time.Minute).UnixMilli()
					}
					_ = json.NewEncoder(w).Encode(map[string]interface{}{"deployments": deployments, "pagination": map[string]interface{}{"next": next}})
					return
				}
				if r.URL.Query().Get("withGitRepoInfo") != "true" {
					t.Error("recovery must request repository identity")
				}
				detail := map[string]interface{}{"id": strings.TrimPrefix(r.URL.Path, "/v13/deployments/"), "projectId": "prj", "createdAt": created.UnixMilli(), "target": nil, "url": "match.vercel.app", "readyState": "READY", "meta": meta}
				git := map[string]interface{}{"type": source.Type, "ref": source.Ref}
				switch source.Type {
				case "github":
					git["repoId"] = json.Number(source.RepoID)
				case "gitlab":
					git["projectId"] = json.Number(source.ProjectID)
				case "bitbucket":
					git["repoUuid"] = source.RepoUUID
					git["workspaceUuid"] = source.WorkspaceUUID
				}
				if !strings.HasPrefix(scenario, "static") {
					detail["gitSource"] = git
				}
				switch scenario {
				case "missing_ref":
					delete(git, "ref")
				case "wrong_repo":
					git["repoId"] = json.Number("42")
				case "wrong_project":
					detail["projectId"] = "other"
				case "outside_window":
					detail["createdAt"] = created.Add(-time.Hour).UnixMilli()
				case "wrong_target":
					detail["target"] = "production"
				case "static_wrong_artifact":
					meta["localcloud_artifact_id"] = "other"
				}
				_ = json.NewEncoder(w).Encode(detail)
			}))
			defer server.Close()
			dep, err := ReconcileRemoteDeployment(context.Background(), NewVercelClient(server.URL, server.Client()), opts)
			switch scenario {
			case "success", "static", "gitlab", "bitbucket":
				if err != nil || dep == nil || dep.DeploymentID() != "dpl" {
					t.Fatalf("recovery = %+v, %v", dep, err)
				}
			case "ambiguous":
				if !errors.Is(err, ErrRecoveryAmbiguous) {
					t.Fatalf("want ambiguous, got %v", err)
				}
			case "pagination_limit", "pagination_cycle":
				if !errors.Is(err, ErrRecoveryTimeout) || pages > 10 {
					t.Fatalf("unbounded/incomplete recovery accepted: pages=%d err=%v", pages, err)
				}
			default:
				if !errors.Is(err, ErrRecoveryInconclusive) {
					t.Fatalf("unverified recovery accepted: %+v, %v", dep, err)
				}
			}
			if scenario == "missing_time" && requests != 0 {
				t.Fatal("missing time scope made provider calls")
			}
			if scenario == "pagination_limit" && pages != 10 {
				t.Fatalf("page limit was not exercised: %d", pages)
			}
		})
	}
}
