package vercel

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeployStaticUploadsContentAddressedFilesAndCreatesPreview(t *testing.T) {
	uploaded := make(map[string][]byte)
	var deployment map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v9/projects/project" {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "project", "name": "static-app"})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v2/files" {
			body, _ := io.ReadAll(r.Body)
			uploaded[r.Header.Get("x-vercel-digest")] = body
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v13/deployments" {
			if r.URL.RawQuery != "" {
				t.Errorf("preview deployment must not add an unexpected query: %s", r.URL.RawQuery)
			}
			_ = json.NewDecoder(r.Body).Decode(&deployment)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "dpl_static", "url": "static.vercel.app", "readyState": "QUEUED"})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	result, err := NewVercelClient(server.URL, server.Client()).DeployStatic(context.Background(), StaticDeploymentOptions{
		Token: "token", ProjectID: "project", Name: "static-app", Target: "preview",
		Files: []StaticUploadFile{{Path: "index.html", Data: []byte("hello")}, {Path: "empty.txt", Data: []byte{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.DeploymentID != "dpl_static" || result.Status != "QUEUED" || result.FileCount != 2 || result.TotalBytes != 5 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if len(uploaded) != 2 {
		t.Fatalf("uploaded %d files, want 2", len(uploaded))
	}
	refs, ok := deployment["files"].([]interface{})
	if !ok || len(refs) != 2 {
		t.Fatalf("deployment files = %#v", deployment["files"])
	}
	if deployment["target"] != nil {
		t.Fatal("preview deployment must omit target")
	}
}

func TestDeployStaticRejectsTraversalAndOversize(t *testing.T) {
	client := NewVercelClient("http://127.0.0.1:1", &http.Client{})
	for _, file := range []StaticUploadFile{{Path: "../secret", Data: []byte("x")}, {Path: "/absolute", Data: []byte("x")}, {Path: "a\\b", Data: []byte("x")}} {
		_, err := client.DeployStatic(context.Background(), StaticDeploymentOptions{Token: "token", ProjectID: "project", Files: []StaticUploadFile{file}})
		if err == nil || !strings.Contains(err.Error(), "path") {
			t.Fatalf("path %q accepted: %v", file.Path, err)
		}
	}
	large := make([]byte, maxStaticFile+1)
	_, err := client.DeployStatic(context.Background(), StaticDeploymentOptions{Token: "token", ProjectID: "project", Files: []StaticUploadFile{{Path: "large.bin", Data: large}}})
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversized file accepted: %v", err)
	}
}

func TestDeployStaticValidatesEntireManifestBeforeProviderCalls(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; http.Error(w, "unexpected provider call", 500) }))
	defer server.Close()
	for _, path := range []string{"z/.env", "z/node_modules/file.js", "z/key.pem", "z/../file", "z\\file", "z:file", "index.html"} {
		_, err := NewVercelClient(server.URL, server.Client()).DeployStatic(context.Background(), StaticDeploymentOptions{Token: "token", ProjectID: "project", Files: []StaticUploadFile{{Path: "index.html", Data: []byte("public")}, {Path: path, Data: []byte("secret")}}})
		if err == nil {
			t.Fatalf("invalid manifest accepted: %s", path)
		}
	}
	if calls != 0 {
		t.Fatalf("sent %d provider requests before manifest validation", calls)
	}
}

func TestDeployStaticTeamScopeDeduplicationAndProjectSafety(t *testing.T) {
	for _, linked := range []bool{false, true} {
		t.Run(map[bool]string{false: "static", true: "linked"}[linked], func(t *testing.T) {
			uploads, creates := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("teamId") != "team-one" {
					t.Errorf("missing team scope on %s", r.URL.Path)
				}
				switch r.URL.Path {
				case "/v9/projects/project":
					project := map[string]interface{}{"id": "project", "name": "static-app"}
					if linked {
						project["link"] = map[string]string{"type": "github"}
					}
					json.NewEncoder(w).Encode(project)
				case "/v2/files":
					uploads++
					w.WriteHeader(200)
				case "/v13/deployments":
					creates++
					var body map[string]interface{}
					json.NewDecoder(r.Body).Decode(&body)
					settings, ok := body["projectSettings"].(map[string]interface{})
					if !ok || settings["framework"] != nil || settings["buildCommand"] != "" || settings["installCommand"] != "" {
						t.Errorf("remote build not disabled: %+v", body)
					}
					json.NewEncoder(w).Encode(map[string]string{"id": "dpl_static", "readyState": "QUEUED"})
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			_, err := NewVercelClient(server.URL, server.Client()).DeployStatic(context.Background(), StaticDeploymentOptions{Token: "token", ProjectID: "project", TeamID: "team-one", Files: []StaticUploadFile{{Path: "index.html", Data: []byte("same")}, {Path: "copy.html", Data: []byte("same")}}})
			if linked {
				if err == nil || uploads != 0 || creates != 0 {
					t.Fatalf("linked project mutated: err=%v uploads=%d creates=%d", err, uploads, creates)
				}
			} else if err != nil || uploads != 1 || creates != 1 {
				t.Fatalf("deduplicated static delivery: err=%v uploads=%d creates=%d", err, uploads, creates)
			}
		})
	}
}

func TestDeployStaticStreamedSPARoutingAndPayload(t *testing.T) {
	var deploymentBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v9/projects/proj-1":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "proj-1", "name": "my-spa"})
		case "/v2/files":
			w.WriteHeader(http.StatusOK)
		case "/v13/deployments":
			_ = json.NewDecoder(r.Body).Decode(&deploymentBody)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "dpl_spa", "url": "spa.vercel.app", "readyState": "READY"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewVercelClient(server.URL, server.Client())
	opts := StaticStreamedDeploymentOptions{
		Token:      "token",
		ProjectID:  "proj-1",
		TeamID:     "team-abc",
		Name:       "my-spa",
		Target:     "production",
		SPARouting: true,
		Files: []StaticFileEntry{
			{
				Path: "index.html",
				Size: int64(len("<!DOCTYPE html>")),
				Open: func() (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("<!DOCTYPE html>")), nil
				},
			},
			{
				Path: "assets/app.js",
				Size: int64(len("console.log('app');")),
				Open: func() (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("console.log('app');")), nil
				},
			},
		},
		Meta: map[string]string{
			"localcloud_op_id":  "op-123",
			"localcloud_app_id": "app-456",
		},
	}

	res, err := client.DeployStaticStreamed(context.Background(), opts)
	if err != nil {
		t.Fatalf("DeployStaticStreamed failed: %v", err)
	}
	if res.DeploymentID != "dpl_spa" || res.Status != "READY" {
		t.Fatalf("unexpected res: %+v", res)
	}

	// Verify target is production
	if deploymentBody["target"] != "production" {
		t.Fatalf("expected production target, got %v", deploymentBody["target"])
	}

	// Verify correlation metadata
	meta, ok := deploymentBody["meta"].(map[string]interface{})
	if !ok || meta["localcloud_op_id"] != "op-123" || meta["localcloud_app_id"] != "app-456" {
		t.Fatalf("missing or invalid meta: %v", deploymentBody["meta"])
	}

	// Verify exact SPA routing rules
	routes, ok := deploymentBody["routes"].([]interface{})
	if !ok || len(routes) != 4 {
		t.Fatalf("expected 4 routing rules, got: %v", deploymentBody["routes"])
	}

	// Rule 1: filesystem
	r0 := routes[0].(map[string]interface{})
	if r0["handle"] != "filesystem" {
		t.Fatalf("rule 0 must be filesystem handle, got %v", r0)
	}

	// Rule 2: 404 for /api
	r1 := routes[1].(map[string]interface{})
	if r1["src"] != "^/api(/.*)?$" || r1["status"] != float64(404) {
		t.Fatalf("rule 1 must be 404 for /api, got %v", r1)
	}

	// Rule 3: 404 for missing static assets (js, css, etc.)
	r2 := routes[2].(map[string]interface{})
	if !strings.Contains(r2["src"].(string), "js|css") || r2["status"] != float64(404) {
		t.Fatalf("rule 2 must be 404 for missing static assets, got %v", r2)
	}

	// Rule 4: rewrite all other routes to /index.html
	r3 := routes[3].(map[string]interface{})
	if r3["src"] != "^/.*$" || r3["dest"] != "/index.html" {
		t.Fatalf("rule 3 must be SPA rewrite to /index.html, got %v", r3)
	}
}

func TestDeployStaticStreamedRecheckIncompatibleSettings(t *testing.T) {
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v9/projects/proj-1":
			callCount++
			if callCount == 1 {
				// Initial check: static compatible
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "proj-1", "name": "my-app"})
			} else {
				// Recheck after uploads: someone linked it to GitHub!
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"id":   "proj-1",
					"name": "my-app",
					"link": map[string]string{"type": "github"},
				})
			}
		case "/v2/files":
			w.WriteHeader(http.StatusOK)
		case "/v13/deployments":
			t.Fatal("deployments API must not be called when recheck detects incompatible settings")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewVercelClient(server.URL, server.Client())
	opts := StaticStreamedDeploymentOptions{
		Token:     "token",
		ProjectID: "proj-1",
		Files: []StaticFileEntry{
			{
				Path: "index.html",
				Size: 5,
				Open: func() (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("hello")), nil
				},
			},
		},
	}

	_, err := client.DeployStaticStreamed(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "settings changed during upload") {
		t.Fatalf("expected settings changed error, got %v", err)
	}
}

func TestDeployStaticStreamedRetryAndCancellation(t *testing.T) {
	t.Run("retry up to 3 times on transient failure", func(t *testing.T) {
		uploadAttempts := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v9/projects/proj-1":
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "proj-1", "name": "app"})
			case "/v2/files":
				uploadAttempts++
				if uploadAttempts < 3 {
					http.Error(w, "server busy", http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(http.StatusOK)
			case "/v13/deployments":
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "dpl_retry", "readyState": "READY"})
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()

		client := NewVercelClient(server.URL, server.Client())
		res, err := client.DeployStaticStreamed(context.Background(), StaticStreamedDeploymentOptions{
			Token:     "token",
			ProjectID: "proj-1",
			Files: []StaticFileEntry{
				{
					Path: "index.html",
					Size: 5,
					Open: func() (io.ReadCloser, error) {
						return io.NopCloser(strings.NewReader("retry")), nil
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("expected success on 3rd attempt, got %v", err)
		}
		if uploadAttempts != 3 || res.DeploymentID != "dpl_retry" {
			t.Fatalf("attempts=%d, result=%+v", uploadAttempts, res)
		}
	})

	t.Run("cancellation stops opening files", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v9/projects/proj-1" {
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "proj-1", "name": "app"})
				return
			}
			http.NotFound(w, r)
		}))
		defer server.Close()

		cancel() // cancel immediately
		client := NewVercelClient(server.URL, server.Client())
		opened := 0
		_, err := client.DeployStaticStreamed(ctx, StaticStreamedDeploymentOptions{
			Token:     "token",
			ProjectID: "proj-1",
			Files: []StaticFileEntry{
				{
					Path: "index.html",
					Size: 5,
					Open: func() (io.ReadCloser, error) {
						opened++
						return io.NopCloser(strings.NewReader("hello")), nil
					},
				},
			},
		})
		if err == nil {
			t.Fatal("expected error on canceled context")
		}
		if opened != 0 {
			t.Fatalf("opened %d files after context canceled, want 0", opened)
		}
	})
}

func TestValidateProjectName(t *testing.T) {
	valid := []string{"my-app", "app123", "test_project", "a"}
	for _, name := range valid {
		if err := ValidateProjectName(name); err != nil {
			t.Errorf("expected valid name %q, got: %v", name, err)
		}
	}

	invalid := []string{"", "My-App", "-app", "_app", "app!", "with space", strings.Repeat("a", 101)}
	for _, name := range invalid {
		if err := ValidateProjectName(name); err == nil {
			t.Errorf("expected invalid name for %q", name)
		}
	}
}

func TestCreateProjectStaticSettings(t *testing.T) {
	var requestBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v9/projects" {
			if r.URL.Query().Get("teamId") != "team-xyz" {
				t.Errorf("missing teamId query, got %s", r.URL.RawQuery)
			}
			_ = json.NewDecoder(r.Body).Decode(&requestBody)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"id":   "prj_created",
				"name": "static-new",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := NewVercelClient(server.URL, server.Client())
	proj, err := client.CreateProject(context.Background(), "token", "team-xyz", "static-new")
	if err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}
	if proj.ID != "prj_created" || proj.Name != "static-new" {
		t.Fatalf("unexpected project: %+v", proj)
	}

	// Verify static defaults were sent in payload
	if requestBody["name"] != "static-new" {
		t.Errorf("name = %v", requestBody["name"])
	}
	if requestBody["framework"] != nil {
		t.Errorf("framework must be nil, got %v", requestBody["framework"])
	}
	if requestBody["buildCommand"] != nil {
		t.Errorf("buildCommand must be nil, got %v", requestBody["buildCommand"])
	}
}

func TestPrepareVercelStaticDeploymentContract(t *testing.T) {
	t.Run("existing compatible project", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v9/projects/prj-exist" {
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "prj-exist", "name": "existing-app"})
				return
			}
			http.NotFound(w, r)
		}))
		defer server.Close()

		client := NewVercelClient(server.URL, server.Client())
		client.lookupIP = func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}
		prep, snap, err := PrepareVercelStaticDeployment(context.Background(), client, PrepareStaticOptions{
			Token:               "token",
			LocalProjectID:      "proj-local",
			ProjectRevision:     3,
			ProviderProjectID:   "prj-exist",
			ProviderProjectName: "existing-app",
			ProviderTeamID:      "team-1",
			Target:              "preview",
			ArtifactID:          "art-999",
			ArtifactFileCount:   5,
			ArtifactTotalBytes:  1024,
			PublicEndpoint:      "https://tunnel.example.com",
			EndpointGeneration:  2,
			SPARouting:          true,
		})
		if err != nil {
			t.Fatalf("PrepareVercelStaticDeployment failed: %v", err)
		}
		if prep.DeliveryMode != "static" || prep.WillCreateProject != false || prep.ProviderProjectID != "prj-exist" {
			t.Fatalf("unexpected prep: %+v", prep)
		}
		if snap.ArtifactID != "art-999" || snap.SPARouting != true {
			t.Fatalf("unexpected snapshot: %+v", snap)
		}
	})

	t.Run("new project preparation validates locally and never calls remote API", func(t *testing.T) {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			http.Error(w, "should not call remote API during new project preparation", http.StatusInternalServerError)
		}))
		defer server.Close()

		client := NewVercelClient(server.URL, server.Client())
		client.lookupIP = func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}
		prep, snap, err := PrepareVercelStaticDeployment(context.Background(), client, PrepareStaticOptions{
			Token:               "token",
			LocalProjectID:      "proj-local",
			ProjectRevision:     1,
			ProviderProjectID:   "", // empty indicates new project!
			ProviderProjectName: "brand-new-project",
			ProviderTeamID:      "team-1",
			Target:              "production",
			ArtifactID:          "art-123",
			ArtifactFileCount:   3,
			ArtifactTotalBytes:  500,
			PublicEndpoint:      "https://tunnel.example.com",
			EndpointGeneration:  1,
			SPARouting:          true,
		})
		if err != nil {
			t.Fatalf("PrepareVercelStaticDeployment failed: %v", err)
		}
		if calls != 0 {
			t.Fatalf("made %d provider calls during new project preparation; expected 0", calls)
		}
		if prep.WillCreateProject != true || prep.IntendedProjectName != "brand-new-project" || prep.ProviderProjectName != "brand-new-project" {
			t.Fatalf("unexpected prep: %+v", prep)
		}
		if snap.ArtifactID != "art-123" {
			t.Fatalf("unexpected snap: %+v", snap)
		}
	})

	t.Run("rejects SSR or Git-linked project", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v9/projects/prj-ssr" {
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"id":        "prj-ssr",
					"name":      "ssr-app",
					"framework": "nextjs",
				})
				return
			}
			http.NotFound(w, r)
		}))
		defer server.Close()

		client := NewVercelClient(server.URL, server.Client())
		client.lookupIP = func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}
		_, _, err := PrepareVercelStaticDeployment(context.Background(), client, PrepareStaticOptions{
			Token:              "token",
			LocalProjectID:     "proj-local",
			ProviderProjectID:  "prj-ssr",
			ArtifactID:         "art-1",
			ArtifactFileCount:  1,
			ArtifactTotalBytes: 10,
			PublicEndpoint:     "https://tunnel.example.com",
		})
		if err == nil || !strings.Contains(err.Error(), "requires an unlinked static project without framework") {
			t.Fatalf("expected framework rejection, got: %v", err)
		}
	})
}
