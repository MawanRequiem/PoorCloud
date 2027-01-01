package projects

import (
	"context"
	"encoding/json"
	"io"
	"localcloud/engine/core"
	"localcloud/engine/process"
	"localcloud/engine/vercel"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func setupStaticServiceWithArtifact(t *testing.T, projectID, serviceID string, port int, files map[string]string) (ServiceConfig, *process.StaticArtifact) {
	t.Helper()
	tempDir := t.TempDir()
	sourceRoot := filepath.Join(tempDir, "src")
	outputDir := filepath.Join(sourceRoot, "dist")
	if err := os.MkdirAll(outputDir, 0700); err != nil {
		t.Fatalf("mkdir dist failed: %v", err)
	}
	for relPath, content := range files {
		fullPath := filepath.Join(outputDir, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(fullPath), 0700); err != nil {
			t.Fatalf("mkdir for file failed: %v", err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0600); err != nil {
			t.Fatalf("write file failed: %v", err)
		}
	}

	service := ServiceConfig{
		ServiceID:   serviceID,
		Role:        ServiceRoleFrontend,
		RootDir:     sourceRoot,
		RuntimeKind: RuntimeKindNative,
		Runtime:     ServiceRuntimeNode,
		PreviewKind: PreviewKindStatic,
		OutputDir:   "dist",
		Port:        port,
		MemoryMB:    512,
		CPUCores:    1,
	}

	artifactBase, err := buildArtifactDirectory(projectID, serviceID)
	if err != nil {
		t.Fatalf("buildArtifactDirectory failed: %v", err)
	}
	staged, err := process.StageStaticArtifact(sourceRoot, outputDir, artifactBase, process.ArtifactLimits{})
	if err != nil {
		t.Fatalf("StageStaticArtifact failed: %v", err)
	}

	key := buildKey{projectID: projectID, serviceID: serviceID}
	runtime, err := staticRuntime(key, artifactBase)
	if err != nil {
		t.Fatalf("staticRuntime failed: %v", err)
	}
	if err := runtime.store.Activate(staged); err != nil {
		t.Fatalf("runtime.store.Activate failed: %v", err)
	}

	return service, staged
}

func mockStaticClient(serverURL string) *vercel.VercelClient {
	c := vercel.NewVercelClient(serverURL, nil)
	c.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	// Mock lookupIP to return public IP for validation
	return c
}

func setVerifiedExternalStaticEndpoint(t *testing.T, id, endpointURL string) {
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

func TestR08NoSourceSecretOutsideRootFiles(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r08-sec"), testConfig(3301, 512))
	if err != nil {
		t.Fatalf("RegisterProject failed: %v", err)
	}

	// Try with PHP source file
	service, artifact := setupStaticServiceWithArtifact(t, id, "static-sec", 3301, map[string]string{
		"index.html": "<!DOCTYPE html>",
		"server.php": "<?php phpinfo(); ?>",
	})

	setVerifiedExternalStaticEndpoint(t, id, "https://8.8.8.8/api")

	if err := changeProject(id, func(p *Project) error {
		p.Config.Services = []ServiceConfig{service}
		p.Config.Frontend = &FrontendConfig{
			ConnectionID: "conn_test",
			ProjectID:    "prj_test",
			TeamID:       "team_test",
			Target:       FrontendTargetPreview,
			EnvKey:       "VITE_API_URL",
		}
		p.Config.VercelDelivery = &VercelDeliveryConfig{
			DeliveryMode:    VercelDeliveryStatic,
			SourceServiceID: service.ServiceID,
		}
		p.Builds = map[string]ServiceBuildRecord{
			service.ServiceID: {
				ProjectID:          id,
				ServiceID:          service.ServiceID,
				BuildOperationID:   "op_sec",
				ConfigRevision:     p.ConfigRevision,
				EndpointSnapshot:   "https://8.8.8.8/api",
				EndpointGeneration: p.EndpointGeneration,
				Purpose:            "build",
				ArtifactID:         artifact.ID,
			},
		}
		return nil
	}); err != nil {
		t.Fatalf("changeProject failed: %v", err)
	}

	client := mockStaticClient("http://127.0.0.1:9")
	_, err = PrepareVercelStaticDeployment(context.Background(), id, 0, func(s, a string) (string, error) {
		return "tok", nil
	}, client)

	if err == nil || !strings.Contains(err.Error(), "private file or server source") {
		t.Fatalf("expected PHP rejection, got %v", err)
	}
}

func TestR08StaleEndpointRevisionArtifactRejection(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r08-stale"), testConfig(3302, 512))
	if err != nil {
		t.Fatalf("RegisterProject failed: %v", err)
	}

	service, artifact := setupStaticServiceWithArtifact(t, id, "static-stale", 3302, map[string]string{
		"index.html": "<!DOCTYPE html>",
	})

	setVerifiedExternalStaticEndpoint(t, id, "https://8.8.8.8/api")

	if err := changeProject(id, func(p *Project) error {
		p.Config.Services = []ServiceConfig{service}
		p.Config.Frontend = &FrontendConfig{
			ConnectionID: "conn_test",
			ProjectID:    "prj_stale",
			TeamID:       "team_stale",
			Target:       FrontendTargetPreview,
			EnvKey:       "VITE_API_URL",
		}
		p.Config.VercelDelivery = &VercelDeliveryConfig{
			DeliveryMode:    VercelDeliveryStatic,
			SourceServiceID: service.ServiceID,
		}
		p.Builds = map[string]ServiceBuildRecord{
			service.ServiceID: {
				ProjectID:          id,
				ServiceID:          service.ServiceID,
				BuildOperationID:   "op_bld",
				ConfigRevision:     p.ConfigRevision,
				EndpointSnapshot:   "https://8.8.8.8/api",
				EndpointGeneration: p.EndpointGeneration,
				Purpose:            "build",
				ArtifactID:         artifact.ID,
			},
		}
		return nil
	}); err != nil {
		t.Fatalf("changeProject failed: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v9/projects/prj_stale" {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "prj_stale", "name": "stale-app"})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := mockStaticClient(server.URL)
	prep, err := PrepareVercelStaticDeployment(context.Background(), id, 0, func(s, a string) (string, error) {
		return "tok", nil
	}, client)
	if err != nil {
		t.Fatalf("PrepareVercelStaticDeployment failed: %v", err)
	}

	// Change EndpointGeneration to simulate changed temporary tunnel
	registry.mu.Lock()
	registry.projects[id].EndpointGeneration = 999
	registry.mu.Unlock()

	_, err = DeployFrontend(context.Background(), id, prep.PreparationID, func(s, a string) (string, error) {
		return "tok", nil
	}, client)

	if err != vercel.ErrPreparationStale {
		t.Fatalf("expected ErrPreparationStale on changed endpoint generation, got: %v", err)
	}
}

func TestR08SameBytesAfterMutableSourceChanges(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r08-mutable"), testConfig(3303, 512))
	if err != nil {
		t.Fatalf("RegisterProject failed: %v", err)
	}

	service, artifact := setupStaticServiceWithArtifact(t, id, "static-mut", 3303, map[string]string{
		"index.html": "<!DOCTYPE html>version-1",
	})

	setVerifiedExternalStaticEndpoint(t, id, "https://8.8.8.8/api")

	if err := changeProject(id, func(p *Project) error {
		p.Config.Services = []ServiceConfig{service}
		p.Config.Frontend = &FrontendConfig{
			ConnectionID: "conn_test",
			ProjectID:    "prj_mut",
			TeamID:       "team_mut",
			Target:       FrontendTargetPreview,
			EnvKey:       "VITE_API_URL",
		}
		p.Config.VercelDelivery = &VercelDeliveryConfig{
			DeliveryMode:    VercelDeliveryStatic,
			SourceServiceID: service.ServiceID,
		}
		p.Builds = map[string]ServiceBuildRecord{
			service.ServiceID: {
				ProjectID:          id,
				ServiceID:          service.ServiceID,
				BuildOperationID:   "op_mut",
				ConfigRevision:     p.ConfigRevision,
				EndpointSnapshot:   "https://8.8.8.8/api",
				EndpointGeneration: p.EndpointGeneration,
				Purpose:            "build",
				ArtifactID:         artifact.ID,
			},
		}
		return nil
	}); err != nil {
		t.Fatalf("changeProject failed: %v", err)
	}

	var uploadedBytes []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v9/projects/prj_mut":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "prj_mut", "name": "mut-app"})
		case "/v2/files":
			uploadedBytes, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
		case "/v13/deployments":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "dpl_mut", "url": "mut.vercel.app", "readyState": "READY"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := mockStaticClient(server.URL)
	prep, err := PrepareVercelStaticDeployment(context.Background(), id, 0, func(s, a string) (string, error) {
		return "tok", nil
	}, client)
	if err != nil {
		t.Fatalf("PrepareVercelStaticDeployment failed: %v", err)
	}

	// Now mutate the source build directory on disk!
	distFile := filepath.Join(service.RootDir, "dist", "index.html")
	if err := os.WriteFile(distFile, []byte("<!DOCTYPE html>MUTATED_ON_DISK_VERSION_2"), 0600); err != nil {
		t.Fatalf("mutate on disk failed: %v", err)
	}

	// Deploy must upload version-1 from immutable artifact store, NOT the mutated disk file!
	res, err := DeployFrontend(context.Background(), id, prep.PreparationID, func(s, a string) (string, error) {
		return "tok", nil
	}, client)
	if err != nil {
		t.Fatalf("DeployFrontend failed: %v", err)
	}
	if res.DeploymentID != "dpl_mut" {
		t.Fatalf("unexpected res: %+v", res)
	}

	if string(uploadedBytes) != "<!DOCTYPE html>version-1" {
		t.Fatalf("expected upload to contain version-1 from immutable lease, got %q", string(uploadedBytes))
	}
}

func TestR08RebuildWhileUploadHoldsOldLease(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r08-rebuild"), testConfig(3304, 512))
	if err != nil {
		t.Fatalf("RegisterProject failed: %v", err)
	}

	service, artifact1 := setupStaticServiceWithArtifact(t, id, "static-reb", 3304, map[string]string{
		"index.html": "<!DOCTYPE html>build-1",
	})

	setVerifiedExternalStaticEndpoint(t, id, "https://8.8.8.8/api")

	if err := changeProject(id, func(p *Project) error {
		p.Config.Services = []ServiceConfig{service}
		p.Config.Frontend = &FrontendConfig{
			ConnectionID: "conn_test",
			ProjectID:    "prj_reb",
			TeamID:       "team_reb",
			Target:       FrontendTargetPreview,
			EnvKey:       "VITE_API_URL",
		}
		p.Config.VercelDelivery = &VercelDeliveryConfig{
			DeliveryMode:    VercelDeliveryStatic,
			SourceServiceID: service.ServiceID,
		}
		p.Builds = map[string]ServiceBuildRecord{
			service.ServiceID: {
				ProjectID:          id,
				ServiceID:          service.ServiceID,
				BuildOperationID:   "op_bld1",
				ConfigRevision:     p.ConfigRevision,
				EndpointSnapshot:   "https://8.8.8.8/api",
				EndpointGeneration: p.EndpointGeneration,
				Purpose:            "build",
				ArtifactID:         artifact1.ID,
			},
		}
		return nil
	}); err != nil {
		t.Fatalf("changeProject failed: %v", err)
	}

	uploadStarted := make(chan struct{})
	continueUpload := make(chan struct{})
	var uploadedContent string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v9/projects/prj_reb":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "prj_reb", "name": "reb-app"})
		case "/v2/files":
			data, _ := io.ReadAll(r.Body)
			uploadedContent = string(data)
			close(uploadStarted)
			<-continueUpload
			w.WriteHeader(http.StatusOK)
		case "/v13/deployments":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "dpl_reb", "readyState": "READY"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := mockStaticClient(server.URL)
	prep, err := PrepareVercelStaticDeployment(context.Background(), id, 0, func(s, a string) (string, error) {
		return "tok", nil
	}, client)
	if err != nil {
		t.Fatalf("PrepareVercelStaticDeployment failed: %v", err)
	}

	deployDone := make(chan error, 1)
	go func() {
		_, err := DeployFrontend(context.Background(), id, prep.PreparationID, func(s, a string) (string, error) {
			return "tok", nil
		}, client)
		deployDone <- err
	}()

	// Wait until upload starts and holds the lease
	<-uploadStarted

	// Now stage and activate artifact 2 (rebuild) while upload holds lease on artifact 1!
	key := buildKey{projectID: id, serviceID: service.ServiceID}
	directory, _ := buildArtifactDirectory(id, service.ServiceID)
	runtime, _ := staticRuntime(key, directory)

	dist2 := filepath.Join(service.RootDir, "dist")
	_ = os.WriteFile(filepath.Join(dist2, "index.html"), []byte("<!DOCTYPE html>build-2"), 0600)
	artifact2, err := process.StageStaticArtifact(service.RootDir, dist2, directory, process.ArtifactLimits{})
	if err != nil {
		t.Fatalf("Stage artifact 2 failed: %v", err)
	}
	if err := runtime.store.Activate(artifact2); err != nil {
		t.Fatalf("Activate artifact 2 failed: %v", err)
	}

	// Release upload block
	close(continueUpload)

	err = <-deployDone
	if err != nil {
		t.Fatalf("DeployFrontend failed: %v", err)
	}

	// Verify upload received build-1 from the retained lease
	if uploadedContent != "<!DOCTYPE html>build-1" {
		t.Fatalf("expected upload to retain build-1, got %q", uploadedContent)
	}
}

func TestR08ProjectRemovalDuringUploadTombstone(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)
	core.SetStorageDir(dir)
	t.Cleanup(core.ResetStorageDir)

	id, err := RegisterProject(testScan("r08-tomb"), testConfig(3305, 512))
	if err != nil {
		t.Fatalf("RegisterProject failed: %v", err)
	}

	// Mark project with an unresolved deployment
	_ = changeProject(id, func(p *Project) error {
		p.Deployment = &FrontendDeployment{
			OperationID: "op_unresolved_123",
			Status:      "unknown",
			TeamID:      "team_rem",
			ProjectID:   "prj_rem",
			Error:       "gateway timeout creating project",
		}
		return nil
	})

	// Unregister/Remove project
	if err := RemoveProject(id); err != nil {
		t.Fatalf("RemoveProject failed: %v", err)
	}

	// Verify tombstone was persisted
	tombstones, err := ListDeploymentTombstones()
	if err != nil {
		t.Fatalf("ListDeploymentTombstones failed: %v", err)
	}
	found := false
	for _, tmb := range tombstones {
		if tmb.ProjectID == id && tmb.Deployment.OperationID == "op_unresolved_123" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected tombstone for %s not found in list: %+v", id, tombstones)
	}

	// Dismiss tombstone
	if err := DismissDeploymentTombstone(id); err != nil {
		t.Fatalf("DismissDeploymentTombstone failed: %v", err)
	}
	tombstonesAfter, _ := ListDeploymentTombstones()
	for _, tmb := range tombstonesAfter {
		if tmb.ProjectID == id {
			t.Fatalf("tombstone %s was not dismissed", id)
		}
	}
}

func TestR08IdenticalContentDeduplicationAndTeamQuery(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r08-dedup"), testConfig(3306, 512))
	if err != nil {
		t.Fatalf("RegisterProject failed: %v", err)
	}

	// Two files with exact identical content
	service, artifact := setupStaticServiceWithArtifact(t, id, "static-dedup", 3306, map[string]string{
		"index.html": "<!DOCTYPE html>shared",
		"copy.html":  "<!DOCTYPE html>shared",
	})

	setVerifiedExternalStaticEndpoint(t, id, "https://8.8.8.8/api")

	if err := changeProject(id, func(p *Project) error {
		p.Config.Services = []ServiceConfig{service}
		p.Config.Frontend = &FrontendConfig{
			ConnectionID: "conn_test",
			ProjectID:    "prj_dedup",
			TeamID:       "team_scope_check",
			Target:       FrontendTargetPreview,
			EnvKey:       "VITE_API_URL",
		}
		p.Config.VercelDelivery = &VercelDeliveryConfig{
			DeliveryMode:    VercelDeliveryStatic,
			SourceServiceID: service.ServiceID,
		}
		p.Builds = map[string]ServiceBuildRecord{
			service.ServiceID: {
				ProjectID:          id,
				ServiceID:          service.ServiceID,
				BuildOperationID:   "op_dedup",
				ConfigRevision:     p.ConfigRevision,
				EndpointSnapshot:   "https://8.8.8.8/api",
				EndpointGeneration: p.EndpointGeneration,
				Purpose:            "build",
				ArtifactID:         artifact.ID,
			},
		}
		return nil
	}); err != nil {
		t.Fatalf("changeProject failed: %v", err)
	}

	var uploadCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("teamId") != "team_scope_check" {
			t.Errorf("missing teamId on %s", r.URL.Path)
		}
		switch r.URL.Path {
		case "/v9/projects/prj_dedup":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "prj_dedup", "name": "dedup-app"})
		case "/v2/files":
			atomic.AddInt32(&uploadCalls, 1)
			w.WriteHeader(http.StatusOK)
		case "/v13/deployments":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "dpl_dedup", "readyState": "READY"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := mockStaticClient(server.URL)
	prep, err := PrepareVercelStaticDeployment(context.Background(), id, 0, func(s, a string) (string, error) {
		return "tok", nil
	}, client)
	if err != nil {
		t.Fatalf("PrepareVercelStaticDeployment failed: %v", err)
	}

	_, err = DeployFrontend(context.Background(), id, prep.PreparationID, func(s, a string) (string, error) {
		return "tok", nil
	}, client)
	if err != nil {
		t.Fatalf("DeployFrontend failed: %v", err)
	}

	// 2 files in manifest, but only 1 upload call due to SHA-1 + size deduplication!
	if atomic.LoadInt32(&uploadCalls) != 1 {
		t.Fatalf("expected exactly 1 upload for identical files, got %d", uploadCalls)
	}
}

func TestR08NewProjectCreationWorkflow(t *testing.T) {
	for _, outcome := range []string{"success", "persist_before_create", "persist_created_id"} {
		t.Run(outcome, func(t *testing.T) { testR08NewProjectCreationWorkflow(t, outcome) })
	}
}

func testR08NewProjectCreationWorkflow(t *testing.T, outcome string) {
	dir := t.TempDir()
	ResetForTesting(dir)
	blockPersistence := func() {
		path := filepath.Join(dir, "projects.json")
		if err := os.Rename(path, path+".saved"); err != nil {
			t.Error(err)
			return
		}
		if err := os.Mkdir(path, 0700); err != nil {
			t.Error(err)
		}
	}
	restorePersistence := func() {
		path := filepath.Join(dir, "projects.json")
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			_ = os.Remove(path)
			_ = os.Rename(path+".saved", path)
		}
	}
	defer restorePersistence()

	id, err := RegisterProject(testScan("r08-new"), testConfig(3307, 512))
	if err != nil {
		t.Fatalf("RegisterProject failed: %v", err)
	}

	service, artifact := setupStaticServiceWithArtifact(t, id, "static-new", 3307, map[string]string{
		"index.html": "<!DOCTYPE html>new-proj",
	})

	setVerifiedExternalStaticEndpoint(t, id, "https://8.8.8.8/api")

	if err := changeProject(id, func(p *Project) error {
		p.Config.Services = []ServiceConfig{service}
		p.Config.Frontend = &FrontendConfig{
			ConnectionID: "conn_test",
			ProjectID:    "", // Empty indicates new project creation flow!
			TeamID:       "team_new",
			Target:       FrontendTargetPreview,
			EnvKey:       "VITE_API_URL",
		}
		p.Config.VercelDelivery = &VercelDeliveryConfig{
			DeliveryMode:    VercelDeliveryStatic,
			SourceServiceID: service.ServiceID,
			ProjectName:     "brand-new-site",
		}
		p.Builds = map[string]ServiceBuildRecord{
			service.ServiceID: {
				ProjectID:          id,
				ServiceID:          service.ServiceID,
				BuildOperationID:   "op_new",
				ConfigRevision:     p.ConfigRevision,
				EndpointSnapshot:   "https://8.8.8.8/api",
				EndpointGeneration: p.EndpointGeneration,
				Purpose:            "build",
				ArtifactID:         artifact.ID,
			},
		}
		return nil
	}); err != nil {
		t.Fatalf("changeProject failed: %v", err)
	}

	var createdProjectBody map[string]interface{}
	var projectCreated atomic.Bool
	var uploads atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v9/projects":
			if r.Method == http.MethodPost {
				projectCreated.Store(true)
				if outcome == "persist_created_id" {
					blockPersistence()
				}
				_ = json.NewDecoder(r.Body).Decode(&createdProjectBody)
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"id":   "prj_remotely_created",
					"name": "brand-new-site",
				})
				return
			}
		case "/v9/projects/prj_remotely_created":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"id":   "prj_remotely_created",
				"name": "brand-new-site",
			})
		case "/v2/files":
			uploads.Add(1)
			w.WriteHeader(http.StatusOK)
		case "/v13/deployments":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"id":         "dpl_new_created",
				"url":        "brand-new.vercel.app",
				"readyState": "READY",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := mockStaticClient(server.URL)

	// Step 1: Preparation must validate locally and NOT create project remotely!
	prep, err := PrepareVercelStaticDeployment(context.Background(), id, 0, func(s, a string) (string, error) {
		return "tok", nil
	}, client)
	if err != nil {
		t.Fatalf("PrepareVercelStaticDeployment failed: %v", err)
	}
	if !prep.WillCreateProject || prep.IntendedProjectName != "brand-new-site" {
		t.Fatalf("unexpected prep: %+v", prep)
	}
	if projectCreated.Load() {
		t.Fatal("project was created during preparation; must be created during deployment execution!")
	}

	// Step 2: Deployment executes project creation, then file uploads, then deployment
	if outcome == "persist_before_create" {
		blockPersistence()
	}
	res, err := DeployFrontend(context.Background(), id, prep.PreparationID, func(s, a string) (string, error) {
		return "tok", nil
	}, client)
	if outcome != "success" {
		if err == nil || uploads.Load() != 0 {
			t.Fatalf("persistence failure continued upload: err=%v uploads=%d", err, uploads.Load())
		}
		if outcome == "persist_before_create" && projectCreated.Load() {
			t.Fatal("provider mutation preceded durable intent")
		}
		if outcome == "persist_created_id" {
			p, _ := SnapshotProject(id)
			if p.Deployment == nil || p.Deployment.Status != "unknown" {
				t.Fatal("lost local persistence was not retained as unknown")
			}
			restorePersistence()
			ResetForTesting(dir)
			if err := LoadPersisted(); err != nil {
				t.Fatal(err)
			}
			p, _ = SnapshotProject(id)
			if p.Deployment == nil || p.Deployment.Status != "unknown" {
				t.Fatal("restart lost unresolved project creation")
			}
		}
		return
	}
	if err != nil {
		t.Fatalf("DeployFrontend failed: %v", err)
	}
	if res.DeploymentID != "dpl_new_created" {
		t.Fatalf("unexpected res: %+v", res)
	}

	if !projectCreated.Load() {
		t.Fatal("project was not created remotely during deployment")
	}

	// Verify project ID was persisted in project config
	p, _ := SnapshotProject(id)
	if p.Config.Frontend.ProjectID != "prj_remotely_created" {
		t.Fatalf("created project ID not persisted in config: %s", p.Config.Frontend.ProjectID)
	}
	if p.Deployment.ProjectID != "prj_remotely_created" {
		t.Fatalf("created project ID not persisted in deployment journal: %s", p.Deployment.ProjectID)
	}
}

func TestR08NewProjectCreationLostResponseYieldsUnknown(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r08-timeout"), testConfig(3308, 512))
	if err != nil {
		t.Fatalf("RegisterProject failed: %v", err)
	}

	service, artifact := setupStaticServiceWithArtifact(t, id, "static-timeout", 3308, map[string]string{
		"index.html": "<!DOCTYPE html>timeout",
	})

	setVerifiedExternalStaticEndpoint(t, id, "https://8.8.8.8/api")

	if err := changeProject(id, func(p *Project) error {
		p.Config.Services = []ServiceConfig{service}
		p.Config.Frontend = &FrontendConfig{
			ConnectionID: "conn_test",
			ProjectID:    "",
			TeamID:       "team_to",
			Target:       FrontendTargetPreview,
			EnvKey:       "VITE_API_URL",
		}
		p.Config.VercelDelivery = &VercelDeliveryConfig{
			DeliveryMode:    VercelDeliveryStatic,
			SourceServiceID: service.ServiceID,
			ProjectName:     "timeout-site",
		}
		p.Builds = map[string]ServiceBuildRecord{
			service.ServiceID: {
				ProjectID:          id,
				ServiceID:          service.ServiceID,
				BuildOperationID:   "op_to",
				ConfigRevision:     p.ConfigRevision,
				EndpointSnapshot:   "https://8.8.8.8/api",
				EndpointGeneration: p.EndpointGeneration,
				Purpose:            "build",
				ArtifactID:         artifact.ID,
			},
		}
		return nil
	}); err != nil {
		t.Fatalf("changeProject failed: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v9/projects" {
			// Simulate 504 gateway timeout
			http.Error(w, "gateway timeout", http.StatusGatewayTimeout)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := mockStaticClient(server.URL)
	prep, err := PrepareVercelStaticDeployment(context.Background(), id, 0, func(s, a string) (string, error) {
		return "tok", nil
	}, client)
	if err != nil {
		t.Fatalf("PrepareVercelStaticDeployment failed: %v", err)
	}

	_, err = DeployFrontend(context.Background(), id, prep.PreparationID, func(s, a string) (string, error) {
		return "tok", nil
	}, client)
	if err == nil {
		t.Fatal("expected error on 504")
	}

	p, _ := SnapshotProject(id)
	if p.Deployment == nil || p.Deployment.Status != "unknown" {
		t.Fatalf("expected deployment status unknown after creation transport failure, got: %+v", p.Deployment)
	}
}

func TestR08LocalAPIRelativeArtifactRejection(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r08-local-api"), testConfig(3309, 512))
	if err != nil {
		t.Fatalf("RegisterProject failed: %v", err)
	}

	service, artifact := setupStaticServiceWithArtifact(t, id, "static-local-api", 3309, map[string]string{
		"index.html": "<!DOCTYPE html>local",
	})

	setVerifiedExternalStaticEndpoint(t, id, "https://8.8.8.8/api")

	if err := changeProject(id, func(p *Project) error {
		p.Config.Services = []ServiceConfig{service}
		p.Config.Frontend = &FrontendConfig{
			ConnectionID: "conn_test",
			ProjectID:    "prj_local",
			TeamID:       "team_local",
			Target:       FrontendTargetPreview,
			EnvKey:       "VITE_API_URL",
		}
		p.Config.VercelDelivery = &VercelDeliveryConfig{
			DeliveryMode:    VercelDeliveryStatic,
			SourceServiceID: service.ServiceID,
		}
		// Build was built with local relative "/api" instead of verified public endpoint
		p.Builds = map[string]ServiceBuildRecord{
			service.ServiceID: {
				ProjectID:          id,
				ServiceID:          service.ServiceID,
				BuildOperationID:   "op_local",
				ConfigRevision:     p.ConfigRevision,
				EndpointSnapshot:   `{"browserURL":"/api","serverURL":"http://127.0.0.1:8080/api"}`,
				EndpointGeneration: p.EndpointGeneration,
				Purpose:            "build",
				ArtifactID:         artifact.ID,
			},
		}
		return nil
	}); err != nil {
		t.Fatalf("changeProject failed: %v", err)
	}

	client := mockStaticClient("http://127.0.0.1:9")
	_, err = PrepareVercelStaticDeployment(context.Background(), id, 0, func(s, a string) (string, error) {
		return "tok", nil
	}, client)

	if err == nil || !strings.Contains(err.Error(), "frontend build was built for local execution") {
		t.Fatalf("expected rejection of local /api artifact for Vercel, got: %v", err)
	}
}

func TestR08DirectStaticRecoveryWorkflow(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)

	id, err := RegisterProject(testScan("r08-rec"), testConfig(3310, 512))
	if err != nil {
		t.Fatalf("RegisterProject failed: %v", err)
	}

	_ = changeProject(id, func(p *Project) error {
		p.Config.Frontend = &FrontendConfig{
			ConnectionID: "conn_test",
			ProjectID:    "prj_rec",
			TeamID:       "team_rec",
			Target:       FrontendTargetPreview,
			EnvKey:       "VITE_API_URL",
		}
		p.Config.VercelDelivery = &VercelDeliveryConfig{
			DeliveryMode: VercelDeliveryStatic,
		}
		p.Deployment = &FrontendDeployment{
			OperationID:    "op_static_lost",
			CreatedAt:      time.Unix(1700000000, 0).UTC().Format(time.RFC3339),
			ArtifactID:     "artifact-recovery",
			ConfigRevision: p.ConfigRevision,
			Status:         "unknown",
			TeamID:         "team_rec",
			ProjectID:      "prj_rec",
		}
		return nil
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v6/deployments" {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"deployments": []map[string]interface{}{
					{
						"uid":        "dpl_recovered_static",
						"url":        "static-rec.vercel.app",
						"readyState": "READY",
						"meta": map[string]string{
							"localcloud_op_id":  "op_static_lost",
							"localcloud_app_id": id,
						},
					},
				},
			})
			return
		}
		if r.URL.Path == "/v13/deployments/dpl_recovered_static" {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "dpl_recovered_static", "projectId": "prj_rec", "createdAt": int64(1700000000000), "url": "static-rec.vercel.app", "readyState": "READY", "meta": map[string]string{"localcloud_op_id": "op_static_lost", "localcloud_app_id": id, "localcloud_artifact_id": "artifact-recovery"}})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := mockStaticClient(server.URL)
	rec, err := RecoverFrontendDeployment(context.Background(), id, "op_static_lost", func(s, a string) (string, error) {
		return "tok", nil
	}, client)
	if err != nil {
		t.Fatalf("RecoverFrontendDeployment failed: %v", err)
	}
	if rec.DeploymentID != "dpl_recovered_static" || rec.Status != "deployed" {
		t.Fatalf("unexpected recovered deployment: %+v", rec)
	}
}
