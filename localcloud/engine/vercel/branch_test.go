package vercel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMissingBranchDoesNotDeployOtherBranch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"deployments":[{"uid":"dpl_main","readyState":"READY","meta":{"githubCommitRef":"main"}}]}`))
	}))
	defer srv.Close()
	c := NewVercelClient(srv.URL, srv.Client())
	d, err := c.GetLatestDeploymentForBranch(context.Background(), "fixture", "project", "", "preview", "feature-only")
	if err == nil {
		t.Fatalf("requested feature-only but selected other branch deployment: %s", d.UID)
	}
}
