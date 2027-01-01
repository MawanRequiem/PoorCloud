package vercel

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

type syncFixture struct {
	project      string
	envs         []VercelEnvVar
	keepOldValue bool
	listStatus   int
	reads        int
	writes       int
	creates      int
	calls        []string
	deployment   map[string]interface{}
}

func newSyncFixture(t *testing.T, f *syncFixture) *VercelClient {
	t.Helper()
	if f.project == "" {
		f.project = `{"id":"project","name":"frontend","link":{"type":"github","repoId":9007199254740993,"productionBranch":"main"}}`
	}
	if f.envs == nil {
		f.envs = []VercelEnvVar{}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		if r.URL.Query().Get("teamId") != "team-fixture" {
			t.Errorf("missing team scope: %s", r.URL)
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/v9/projects/project":
			fmt.Fprint(w, f.project)
		case r.Method == "GET" && r.URL.Path == "/v10/projects/project/env":
			f.reads++
			if r.URL.Query().Get("decrypt") != "true" {
				t.Error("value verification needs decrypted env values")
			}
			if f.listStatus != 0 {
				w.WriteHeader(f.listStatus)
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"envs": f.envs})
		case r.Method == "POST" && r.URL.Path == "/v9/projects/project/env":
			f.writes++
			var e VercelEnvVar
			if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
				t.Error(err)
			}
			if !f.keepOldValue {
				f.envs = []VercelEnvVar{e}
			}
			fmt.Fprint(w, `{}`)
		case r.Method == "POST" && r.URL.Path == "/v13/deployments":
			f.creates++
			if err := json.NewDecoder(r.Body).Decode(&f.deployment); err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, `{"id":"dpl_new","url":"new.vercel.app","readyState":"QUEUED"}`)
		default:
			t.Errorf("unexpected request (must not read deployment history): %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return NewVercelClient(server.URL, server.Client())
}
func syncOptions() SyncOptions {
	return SyncOptions{Token: "token", ProjectID: "project", TeamID: "team-fixture", EnvKey: "VITE_API_URL", BackendURL: "https://8.8.8.8/api", Target: "preview", GitBranch: "feature/signup"}
}
func exactEnv(opts SyncOptions) VercelEnvVar {
	return VercelEnvVar{ID: "env", Key: opts.EnvKey, Value: opts.BackendURL, Target: []string{opts.Target}, GitBranch: opts.GitBranch}
}

func TestSyncFrontendUsesCurrentGitLinkWithoutDeploymentHistory(t *testing.T) {
	f := &syncFixture{}
	result, err := SyncFrontend(context.Background(), newSyncFixture(t, f), syncOptions())
	if err != nil {
		t.Fatal(err)
	}
	if !result.EnvUpdated || result.DeploymentID != "dpl_new" || result.Status != "QUEUED" {
		t.Fatalf("result: %+v", result)
	}
	if f.reads != 2 || f.writes != 1 || f.creates != 1 {
		t.Fatalf("unsafe operation counts: %+v", f)
	}
	source := f.deployment["gitSource"].(map[string]interface{})
	if source["repoId"] != "9007199254740993" || source["ref"] != "feature/signup" || source["sha"] != nil || len(source) != 3 {
		t.Fatalf("source: %#v", source)
	}
	if f.deployment["target"] != nil || f.deployment["deploymentId"] != nil {
		t.Fatalf("preview payload inherited deployment or production: %+v", f.deployment)
	}
	want := []string{"GET /v9/projects/project", "GET /v10/projects/project/env", "POST /v9/projects/project/env", "GET /v10/projects/project/env", "POST /v13/deployments"}
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("request order: %v", f.calls)
	}
	if e := f.envs[0]; len(e.Target) != 1 || e.Target[0] != "preview" || e.GitBranch != "feature/signup" {
		t.Fatalf("wrong scope: %+v", e)
	}
}

func TestSyncFrontendAlreadyMatchingSkipsWrite(t *testing.T) {
	opts := syncOptions()
	f := &syncFixture{envs: []VercelEnvVar{exactEnv(opts)}}
	result, err := SyncFrontend(context.Background(), newSyncFixture(t, f), opts)
	if err != nil {
		t.Fatal(err)
	}
	if result.EnvUpdated || f.writes != 0 || f.creates != 1 {
		t.Fatalf("unexpected mutations: %+v", f)
	}
}

func TestSyncFrontendEnvironmentSafety(t *testing.T) {
	for _, kind := range []string{"shared targets", "custom environment", "duplicates", "read failure", "write not visible", "wrong branch", "different branch needs scoped write"} {
		t.Run(kind, func(t *testing.T) {
			opts := syncOptions()
			e := exactEnv(opts)
			f := &syncFixture{}
			switch kind {
			case "shared targets":
				e.Target = []string{"preview", "production"}
				f.envs = []VercelEnvVar{e}
			case "custom environment":
				e.CustomEnvironmentIDs = []string{"staging"}
				f.envs = []VercelEnvVar{e}
			case "duplicates":
				f.envs = []VercelEnvVar{e, e}
			case "read failure":
				f.listStatus = 503
			case "write not visible":
				f.keepOldValue = true
			case "wrong branch":
				e.GitBranch = "other"
				f.envs = []VercelEnvVar{e}
				f.keepOldValue = true
			case "different branch needs scoped write":
				e.GitBranch = "other"
				f.envs = []VercelEnvVar{e}
			}
			_, err := SyncFrontend(context.Background(), newSyncFixture(t, f), opts)
			if kind == "different branch needs scoped write" {
				if err != nil || f.writes != 1 || f.creates != 1 {
					t.Fatalf("scope was not isolated: %v %+v", err, f)
				}
			} else {
				if err == nil || f.creates != 0 {
					t.Fatalf("unsafe deployment: %v %+v", err, f)
				}
				if kind != "write not visible" && kind != "wrong branch" && f.writes != 0 {
					t.Fatalf("unsafe mutation: %+v", f)
				}
			}
		})
	}
}

func TestSyncFrontendProductionUsesLinkedBranch(t *testing.T) {
	opts := syncOptions()
	opts.Target = "production"
	opts.GitBranch = ""
	f := &syncFixture{}
	_, err := SyncFrontend(context.Background(), newSyncFixture(t, f), opts)
	if err != nil {
		t.Fatal(err)
	}
	source := f.deployment["gitSource"].(map[string]interface{})
	if source["ref"] != "main" || f.deployment["target"] != "production" || f.envs[0].GitBranch != "" {
		t.Fatalf("production scope: %+v", f)
	}
}

func TestSyncFrontendRejectsInvalidSourcesBeforeWrites(t *testing.T) {
	for _, link := range []string{`null`, `{"type":"github","repoId":0}`, `{"type":"github","repoId":{}}`, `{"type":"github","repoId":"not-a-number"}`, `{"type":"unknown","repoId":1}`} {
		t.Run(link, func(t *testing.T) {
			f := &syncFixture{project: `{"id":"project","name":"frontend","link":` + link + `}`}
			_, err := SyncFrontend(context.Background(), newSyncFixture(t, f), syncOptions())
			if err == nil || f.writes != 0 || f.creates != 0 {
				t.Fatalf("invalid link accepted: %v", err)
			}
		})
	}
}

func TestSyncFrontendRejectsLocalEndpointsBeforeProviderCalls(t *testing.T) {
	for _, endpoint := range []string{"http://api.example.com", "https://localhost", "https://api.localhost.", "https://127.0.0.1", "https://10.0.0.1", "https://[::1]", "https://[::ffff:192.168.1.1]", "https://[fe80::1]", "https://0.0.0.0", "https://224.0.0.1", "https://100.64.0.1", "https://api.internal", "https://api.example.com?token=secret", "https://user:pass@api.example.com", "https://api.example.com:0"} {
		t.Run(endpoint, func(t *testing.T) {
			opts := syncOptions()
			opts.BackendURL = endpoint
			f := &syncFixture{}
			_, err := SyncFrontend(context.Background(), newSyncFixture(t, f), opts)
			if err == nil || len(f.calls) != 0 {
				t.Fatalf("endpoint accepted or provider contacted: %v %v", err, f.calls)
			}
		})
	}
}

func TestSyncFrontendRejectsPrivateDNSAnswerBeforeProviderCalls(t *testing.T) {
	f := &syncFixture{}
	client := newSyncFixture(t, f)
	client.lookupIP = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}, {IP: net.ParseIP("192.168.1.1")}}, nil
	}
	opts := syncOptions()
	opts.BackendURL = "https://api.example.com"
	_, err := SyncFrontend(context.Background(), client, opts)
	if err == nil || !strings.Contains(err.Error(), "private") || len(f.calls) != 0 {
		t.Fatalf("private DNS accepted: %v %v", err, f.calls)
	}
}

func TestSyncFrontendRequiresExplicitPreviewRef(t *testing.T) {
	for _, ref := range []string{"", "../main", "-main", "feature//test", "main.lock", "feature test"} {
		f := &syncFixture{}
		opts := syncOptions()
		opts.GitBranch = ref
		_, err := SyncFrontend(context.Background(), newSyncFixture(t, f), opts)
		if err == nil || len(f.calls) != 0 {
			t.Fatalf("invalid preview ref %q accepted: %v", ref, err)
		}
	}
}

func TestSyncStopsAtEachStaleEndpointBoundary(t *testing.T) {
	for _, allowed := range []int{0, 1} {
		f := &syncFixture{}
		opts := syncOptions()
		checks := 0
		opts.BeforeWrite = func() error {
			checks++
			if checks > allowed {
				return context.Canceled
			}
			return nil
		}
		_, err := SyncFrontend(context.Background(), newSyncFixture(t, f), opts)
		if err != context.Canceled || f.writes != allowed || f.creates != 0 {
			t.Fatalf("writes=%d deployments=%d err=%v", f.writes, f.creates, err)
		}
	}
}
