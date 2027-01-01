package vercel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVercelClientErrorMapping(t *testing.T) {
	cases := []struct {
		status  int
		wantErr error
	}{
		{http.StatusUnauthorized, ErrVercelAuth},
		{http.StatusForbidden, ErrVercelForbidden},
		{http.StatusNotFound, ErrVercelNotFound},
		{http.StatusTooManyRequests, ErrVercelRateLimit},
		{http.StatusInternalServerError, ErrVercelServer},
	}

	for _, c := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(`{"error":"test error"}`))
		}))

		client := NewVercelClient(server.URL, server.Client())
		_, err := client.GetProject(context.Background(), "tok", "proj", "")
		server.Close()

		if err == nil {
			t.Fatalf("expected error for HTTP %d, got nil", c.status)
		}
		if !errors.Is(err, c.wantErr) {
			t.Fatalf("status %d: expected error %v, got %v", c.status, c.wantErr, err)
		}
	}
}

// R08 regression: Vercel create-deployment returns "id", not "uid".
// DeploymentID() must prefer "id" over "uid".
func TestCreateDeploymentResponseDeploymentID(t *testing.T) {
	cases := []struct {
		name     string
		id       string
		uid      string
		expected string
	}{
		{"id only (create response)", "dpl_abc123", "", "dpl_abc123"},
		{"uid only (legacy)", "", "dpl_legacy456", "dpl_legacy456"},
		{"both fields (id wins)", "dpl_primary", "dpl_fallback", "dpl_primary"},
		{"neither field", "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &CreateDeploymentResponse{ID: c.id, UID: c.uid}
			got := r.DeploymentID()
			if got != c.expected {
				t.Fatalf("DeploymentID() = %q, want %q", got, c.expected)
			}
		})
	}
}

func TestGetLatestDeploymentForBranchPrefersMatchingBranchAndReady(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/deployments") {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"deployments": []map[string]interface{}{
					{
						"uid":        "dep-main-building",
						"name":       "app",
						"readyState": "BUILDING",
						"meta":       map[string]string{"githubCommitRef": "main"},
					},
					{
						"uid":        "dep-feature-ready",
						"name":       "app",
						"readyState": "READY",
						"meta":       map[string]string{"githubCommitRef": "feature-auth"},
					},
					{
						"uid":        "dep-main-ready",
						"name":       "app",
						"readyState": "READY",
						"meta":       map[string]string{"githubCommitRef": "main"},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := NewVercelClient(server.URL, server.Client())

	// Test 1: Query for main branch — should pick dep-main-ready (READY on main), not dep-main-building
	depMain, err := client.GetLatestDeploymentForBranch(context.Background(), "token", "p1", "", "preview", "main")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if depMain.UID != "dep-main-ready" {
		t.Fatalf("expected dep-main-ready, got %s", depMain.UID)
	}

	// Test 2: Query for feature-auth branch — should pick dep-feature-ready
	depFeat, err := client.GetLatestDeploymentForBranch(context.Background(), "token", "p1", "", "preview", "feature-auth")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if depFeat.UID != "dep-feature-ready" {
		t.Fatalf("expected dep-feature-ready, got %s", depFeat.UID)
	}
}
