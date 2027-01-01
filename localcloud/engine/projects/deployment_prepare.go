package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"localcloud/engine/vercel"
)

// PrepareVercelDeployment implements the read-only deployment preparation contract.
// It resolves credentials, checks project ownership and revision, verifies that the
// public endpoint is ready, and performs bounded provider reads only.
func PrepareVercelDeployment(ctx context.Context, id string, expectedRevision int64, secretResolver func(service, account string) (string, error), client *vercel.VercelClient) (*vercel.DeploymentPreparation, error) {
	p, err := SnapshotProject(id)
	if err != nil {
		return nil, err
	}
	if p.Config.VercelDelivery != nil && p.Config.VercelDelivery.DeliveryMode == VercelDeliveryStatic {
		return PrepareVercelStaticDeployment(ctx, id, expectedRevision, secretResolver, client)
	}
	if expectedRevision > 0 && p.ConfigRevision != expectedRevision {
		return nil, fmt.Errorf("project configuration revision mismatch: expected %d, got %d", expectedRevision, p.ConfigRevision)
	}
	if p.Config.Frontend == nil {
		return nil, fmt.Errorf("no frontend connection configured")
	}
	if p.Config.BackendEndpoint != nil && p.Config.BackendEndpoint.Mode == EndpointModeLocal {
		return nil, fmt.Errorf("local-only backend cannot be deployed to Vercel; select tunnel or external backend")
	}

	// Verify public endpoint readiness
	if p.PublicHealth.Status != "healthy" {
		if _, err = CheckPublicBackend(ctx, id, p.ConfigRevision); err != nil {
			return nil, err
		}
		p, err = SnapshotProject(id)
		if err != nil {
			return nil, err
		}
	}
	backendURL, err := FrontendBackendURL(p)
	if err != nil {
		return nil, err
	}

	f := p.Config.Frontend
	token, err := secretResolver("provider.vercel", f.ConnectionID)
	if err != nil {
		return nil, fmt.Errorf("Vercel credentials unavailable: %w", err)
	}

	envKey, _ := f.BindingFor(EndpointConsumerBrowser)
	if envKey == "" {
		envKey = "VITE_API_URL"
	}

	prep, _, err := vercel.PrepareVercelGitDeployment(ctx, client, vercel.PrepareGitOptions{
		Token:              token,
		LocalProjectID:     id,
		ProjectRevision:    p.ConfigRevision,
		ProviderProjectID:  f.ProjectID,
		ProviderTeamID:     f.TeamID,
		Target:             string(f.Target),
		Branch:             f.Branch,
		PublicEndpoint:     backendURL,
		EnvKey:             envKey,
		EndpointGeneration: p.EndpointGeneration,
	})
	return prep, err
}

// PrepareVercelStaticDeployment prepares direct static delivery for a local owned artifact.
func PrepareVercelStaticDeployment(ctx context.Context, id string, expectedRevision int64, secretResolver func(service, account string) (string, error), client *vercel.VercelClient) (*vercel.DeploymentPreparation, error) {
	p, err := SnapshotProject(id)
	if err != nil {
		return nil, err
	}
	if expectedRevision > 0 && p.ConfigRevision != expectedRevision {
		return nil, fmt.Errorf("project configuration revision mismatch: expected %d, got %d", expectedRevision, p.ConfigRevision)
	}
	if p.Config.Frontend == nil {
		return nil, fmt.Errorf("no frontend connection configured")
	}
	if p.Config.BackendEndpoint != nil && p.Config.BackendEndpoint.Mode == EndpointModeLocal {
		return nil, fmt.Errorf("local-only backend cannot be deployed to Vercel; select tunnel or external backend")
	}

	// Verify public endpoint readiness
	if p.PublicHealth.Status != "healthy" {
		if _, err = CheckPublicBackend(ctx, id, p.ConfigRevision); err != nil {
			return nil, err
		}
		p, err = SnapshotProject(id)
		if err != nil {
			return nil, err
		}
	}
	backendURL, err := FrontendBackendURL(p)
	if err != nil {
		return nil, err
	}

	f := p.Config.Frontend
	token, err := secretResolver("provider.vercel", f.ConnectionID)
	if err != nil {
		return nil, fmt.Errorf("Vercel credentials unavailable: %w", err)
	}

	// Resolve the source frontend service
	var service *ServiceConfig
	sourceServiceID := ""
	if p.Config.VercelDelivery != nil && p.Config.VercelDelivery.SourceServiceID != "" {
		sourceServiceID = p.Config.VercelDelivery.SourceServiceID
	}
	for i := range p.Config.Services {
		s := &p.Config.Services[i]
		if sourceServiceID != "" && s.ServiceID == sourceServiceID {
			service = s
			break
		}
		if sourceServiceID == "" && (s.PreviewKind == PreviewKindStatic || s.Role == ServiceRoleWeb) {
			service = s
			break
		}
	}
	if service == nil {
		return nil, fmt.Errorf("source frontend service not found in project configuration")
	}

	// Boundary rule 1: Direct upload accepts only static/SPA artifacts, never .next, server bundle, PHP source
	if service.PreviewKind != PreviewKindStatic {
		return nil, fmt.Errorf("direct static delivery accepts only static/SPA artifacts; service %s is configured as %s; use Git delivery for SSR", service.ServiceID, service.PreviewKind)
	}

	// Inspect service build record
	build, hasBuild := p.Builds[service.ServiceID]
	if !hasBuild || build.ArtifactID == "" {
		return nil, fmt.Errorf("frontend service %s must be built before preparing static deployment", service.ServiceID)
	}
	if build.ConfigRevision != p.ConfigRevision {
		return nil, fmt.Errorf("project configuration changed since frontend build; rebuild service %s before deploying", service.ServiceID)
	}
	if build.EndpointGeneration != p.EndpointGeneration {
		return nil, fmt.Errorf("temporary tunnel endpoint has changed since frontend build; rebuild service %s before deploying", service.ServiceID)
	}

	// Boundary rule 5: A local /api artifact cannot be relabeled as suitable for a Vercel frontend requiring an absolute URL
	if !strings.HasPrefix(build.EndpointSnapshot, "https://") && strings.Contains(build.EndpointSnapshot, "/api") {
		return nil, fmt.Errorf("frontend build was built for local execution; rebuild service %s with verified public endpoint before deploying to Vercel", service.ServiceID)
	}

	// Lease artifact to inspect manifest and validate file paths and sizes
	key := buildKey{projectID: id, serviceID: service.ServiceID}
	directory, err := buildArtifactDirectory(id, service.ServiceID)
	if err != nil {
		return nil, err
	}
	runtime, err := staticRuntime(key, directory)
	if err != nil {
		return nil, err
	}
	lease, err := runtime.store.Acquire(build.ArtifactID)
	if err != nil {
		return nil, fmt.Errorf("acquire artifact lease: %w", err)
	}
	defer lease.Release()

	meta := lease.Metadata()
	if len(meta.Files) == 0 {
		return nil, fmt.Errorf("static artifact %s contains no files", build.ArtifactID)
	}
	for _, f := range meta.Files {
		if _, err := vercel.ValidateStaticUploadPath(f.Path); err != nil {
			return nil, err
		}
	}

	projectName := ""
	if p.Config.VercelDelivery != nil {
		projectName = p.Config.VercelDelivery.ProjectName
	}
	if projectName == "" {
		projectName = f.ProjectID
	}

	prep, _, err := vercel.PrepareVercelStaticDeployment(ctx, client, vercel.PrepareStaticOptions{
		Token:               token,
		LocalProjectID:      id,
		ProjectRevision:     p.ConfigRevision,
		ProviderProjectID:   f.ProjectID,
		ProviderProjectName: projectName,
		ProviderTeamID:      f.TeamID,
		Target:              string(f.Target),
		ArtifactID:          build.ArtifactID,
		ArtifactFileCount:   len(meta.Files),
		ArtifactTotalBytes:  meta.TotalSize,
		PublicEndpoint:      backendURL,
		EndpointGeneration:  p.EndpointGeneration,
		SPARouting:          true,
	})
	return prep, err
}

// DeployFrontend consumes an approved preparation ID and executes the deployment mutation sequence.
func DeployFrontend(ctx context.Context, id, preparationID string, secretResolver func(service, account string) (string, error), client *vercel.VercelClient) (*vercel.SyncResult, error) {
	// Consume preparation once under admission
	token, err := AcquireProjectAdmission(id, "deploy frontend")
	if err != nil {
		p, _ := SnapshotProject(id)
		if p != nil && p.Deployment != nil && (p.Deployment.Status == "syncing" || p.Deployment.Status == "creating") {
			return &vercel.SyncResult{
				DeploymentID:  p.Deployment.DeploymentID,
				DeploymentURL: p.Deployment.URL,
				Status:        p.Deployment.Status,
			}, nil
		}
		return nil, err
	}
	snap, err := vercel.ConsumePreparation(id, preparationID)
	token.Release()
	if err != nil {
		p, _ := SnapshotProject(id)
		if p != nil && p.Deployment != nil && (p.Deployment.Status == "syncing" || p.Deployment.Status == "creating") {
			return &vercel.SyncResult{
				DeploymentID:  p.Deployment.DeploymentID,
				DeploymentURL: p.Deployment.URL,
				Status:        p.Deployment.Status,
			}, nil
		}
		return nil, err
	}

	if snap.Preparation.DeliveryMode == "static" {
		return deployStaticFrontend(ctx, id, snap, secretResolver, client)
	}

	p, err := SnapshotProject(id)
	if err != nil {
		return nil, err
	}
	if p.ConfigRevision != snap.Preparation.ProjectRevision {
		return nil, vercel.ErrPreparationStale
	}
	if p.EndpointGeneration != snap.EndpointGeneration {
		return nil, vercel.ErrPreparationStale
	}

	// 1. Reserve application operation & persist deployment journal before first provider write
	operation, err := BeginFrontendDeploymentExplicit(id, snap.ForceNew)
	if err != nil {
		return nil, err
	}

	// 2. Re-read selected project/Git link and affected env definitions immediately before mutation
	remoteProj, err := client.GetProject(ctx, snap.Token, snap.Preparation.ProviderProjectID, snap.Preparation.ProviderTeamID)
	if err != nil {
		_ = FinishFrontendDeployment(id, operation.OperationID, "", "", "failed", fmt.Sprintf("failed re-reading remote project: %v", err))
		return nil, vercel.ErrPreparationStale
	}
	remoteSource, err := vercel.GitSourceFromLink(remoteProj.Link, snap.Preparation.Branch)
	if err != nil || remoteSource.Summary() != snap.ResolvedSource.Summary() {
		_ = FinishFrontendDeployment(id, operation.OperationID, "", "", "failed", "remote project Git link changed")
		return nil, vercel.ErrPreparationStale
	}

	remoteEnvs, err := client.ListEnvVars(ctx, snap.Token, snap.Preparation.ProviderProjectID, snap.Preparation.ProviderTeamID)
	if err != nil {
		_ = FinishFrontendDeployment(id, operation.OperationID, "", "", "failed", fmt.Sprintf("failed re-reading remote envs: %v", err))
		return nil, vercel.ErrPreparationStale
	}

	// Compare current env changes with preparation
	currentChanges, err := vercel.CalculateEnvChanges(remoteEnvs, snap.BindingKey, snap.BackendURL, snap.Preparation.Target, snap.Preparation.Branch)
	if err != nil || len(currentChanges) != len(snap.Preparation.EnvChanges) {
		_ = FinishFrontendDeployment(id, operation.OperationID, "", "", "failed", "remote environment variables changed")
		return nil, vercel.ErrPreparationStale
	}

	// 3. Update only exact authorized env scopes
	for _, change := range snap.Preparation.EnvChanges {
		if change.Action == vercel.EnvChangeMatch {
			continue
		}
		if err := client.UpsertScopedEnvVar(ctx, snap.Token, snap.Preparation.ProviderProjectID, snap.Preparation.ProviderTeamID, change.Key, snap.BackendURL, []string{change.Target}, change.GitBranch); err != nil {
			_ = FinishFrontendDeployment(id, operation.OperationID, "", "", "failed", fmt.Sprintf("failed updating env %s: %v", change.Key, err))
			return nil, err
		}
	}

	// Verify envs after write
	verifiedEnvs, err := client.ListEnvVars(ctx, snap.Token, snap.Preparation.ProviderProjectID, snap.Preparation.ProviderTeamID)
	if err != nil {
		_ = FinishFrontendDeployment(id, operation.OperationID, "", "", "failed", "environment was updated but could not be verified")
		return nil, err
	}
	for _, change := range snap.Preparation.EnvChanges {
		changesAfter, err := vercel.CalculateEnvChanges(verifiedEnvs, change.Key, snap.BackendURL, change.Target, change.GitBranch)
		if err != nil || len(changesAfter) == 0 || changesAfter[0].Action != vercel.EnvChangeMatch {
			_ = FinishFrontendDeployment(id, operation.OperationID, "", "", "failed", fmt.Sprintf("environment variable %s scope verification failed after write", change.Key))
			return nil, fmt.Errorf("environment variable %s scope verification failed after write", change.Key)
		}
	}

	// 4. Persist creating and send deployment creation with correlation metadata
	sourceJSON, err := json.Marshal(snap.ResolvedSource)
	if err != nil {
		return nil, err
	}
	if err := changeProject(id, func(p *Project) error {
		if p.Deployment == nil || p.Deployment.OperationID != operation.OperationID {
			return fmt.Errorf("deployment operation was replaced")
		}
		p.Deployment.SourceIdentity = string(sourceJSON)
		p.Deployment.Phase = "creating"
		p.Deployment.CreatedAt = time.Now().UTC().Format(time.RFC3339)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("persist deployment request intent: %w", err)
	}
	meta := map[string]string{
		"localcloud_op_id":  operation.OperationID,
		"localcloud_app_id": id,
	}
	dep, err := client.CreateGitDeploymentWithMeta(ctx, snap.Token, snap.Preparation.ProviderProjectID, snap.Preparation.ProviderTeamID, snap.Preparation.ProviderProjectName, snap.Preparation.Target, snap.ResolvedSource, meta)
	if err != nil {
		var creationErr *vercel.DeploymentCreationError
		failureStatus := "failed"
		if errors.As(err, &creationErr) {
			failureStatus = "unknown"
		}
		_ = FinishFrontendDeployment(id, operation.OperationID, "", "", failureStatus, err.Error())
		return nil, err
	}

	depID := dep.DeploymentID()
	depURL := dep.URL
	readyState := dep.ReadyState
	if readyState == "" {
		readyState = "QUEUED"
	}
	status := "syncing"
	if readyState == "READY" {
		status = "deployed"
	} else if readyState == "ERROR" || readyState == "CANCELED" {
		status = "failed"
	}

	if err := FinishFrontendDeployment(id, operation.OperationID, depID, depURL, status, ""); err != nil {
		return nil, fmt.Errorf("deployment created (%s) but failed to persist locally: %w", depID, err)
	}

	return &vercel.SyncResult{
		EnvUpdated:    true,
		DeploymentID:  depID,
		DeploymentURL: depURL,
		Status:        readyState,
	}, nil
}

func deployStaticFrontend(ctx context.Context, id string, snap *vercel.TrustedPreparationSnapshot, secretResolver func(service, account string) (string, error), client *vercel.VercelClient) (*vercel.SyncResult, error) {
	p, err := SnapshotProject(id)
	if err != nil {
		return nil, err
	}
	if p.ConfigRevision != snap.Preparation.ProjectRevision {
		return nil, vercel.ErrPreparationStale
	}
	if p.EndpointGeneration != snap.EndpointGeneration {
		return nil, vercel.ErrPreparationStale
	}

	var service *ServiceConfig
	sourceServiceID := ""
	if p.Config.VercelDelivery != nil && p.Config.VercelDelivery.SourceServiceID != "" {
		sourceServiceID = p.Config.VercelDelivery.SourceServiceID
	}
	for i := range p.Config.Services {
		s := &p.Config.Services[i]
		if sourceServiceID != "" && s.ServiceID == sourceServiceID {
			service = s
			break
		}
		if sourceServiceID == "" && (s.PreviewKind == PreviewKindStatic || s.Role == ServiceRoleWeb) {
			service = s
			break
		}
	}
	if service == nil {
		return nil, fmt.Errorf("source frontend service not found")
	}
	build, hasBuild := p.Builds[service.ServiceID]
	if !hasBuild || build.ArtifactID != snap.ArtifactID || build.EndpointGeneration != snap.EndpointGeneration {
		return nil, vercel.ErrPreparationStale
	}

	// 1. Acquire exact owned artifact lease and retain it until all upload readers close
	key := buildKey{projectID: id, serviceID: service.ServiceID}
	directory, err := buildArtifactDirectory(id, service.ServiceID)
	if err != nil {
		return nil, err
	}
	runtime, err := staticRuntime(key, directory)
	if err != nil {
		return nil, err
	}
	lease, err := runtime.store.Acquire(snap.ArtifactID)
	if err != nil {
		return nil, fmt.Errorf("acquire artifact lease: %w", err)
	}
	defer lease.Release()

	meta := lease.Metadata()
	if len(meta.Files) != snap.Preparation.FileCount || meta.TotalSize != snap.Preparation.TotalBytes {
		return nil, vercel.ErrPreparationStale
	}

	// 2. Reserve application operation & persist deployment journal before first provider write
	operation, err := BeginFrontendDeploymentExplicit(id, snap.ForceNew)
	if err != nil {
		return nil, err
	}

	providerProjectID := snap.Preparation.ProviderProjectID
	providerProjectName := snap.Preparation.ProviderProjectName

	// 3. Handle new project creation if needed
	if err := changeProject(id, func(p *Project) error {
		if p.Deployment == nil || p.Deployment.OperationID != operation.OperationID {
			return fmt.Errorf("deployment operation was replaced")
		}
		p.Deployment.ArtifactID = snap.ArtifactID
		return nil
	}); err != nil {
		return nil, fmt.Errorf("persist artifact identity: %w", err)
	}
	if snap.Preparation.WillCreateProject {
		if err := changeProject(id, func(proj *Project) error {
			if proj.Deployment == nil || proj.Deployment.OperationID != operation.OperationID {
				return fmt.Errorf("deployment operation was replaced")
			}
			if proj.Deployment != nil {
				proj.Deployment.Status = "creating_project"
				proj.Deployment.Phase = "creating_project"
				proj.Deployment.TeamID = snap.Preparation.ProviderTeamID
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("persist project creation intent: %w", err)
		}
		createdProj, err := client.CreateProject(ctx, snap.Token, snap.Preparation.ProviderTeamID, snap.Preparation.IntendedProjectName)
		if err != nil {
			var projErr *vercel.ProjectCreationError
			failureStatus := "failed"
			if errors.As(err, &projErr) {
				failureStatus = "unknown"
			}
			_ = FinishFrontendDeployment(id, operation.OperationID, "", "", failureStatus, fmt.Sprintf("project creation: %v", err))
			return nil, err
		}
		providerProjectID = createdProj.ID
		providerProjectName = createdProj.Name

		// Persist the returned project ID before uploads!
		if err := changeProject(id, func(proj *Project) error {
			if proj.Deployment == nil || proj.Deployment.OperationID != operation.OperationID {
				return fmt.Errorf("deployment operation was replaced")
			}
			if proj.Config.Frontend != nil {
				proj.Config.Frontend.ProjectID = createdProj.ID
			}
			if proj.Deployment != nil {
				proj.Deployment.ProjectID = createdProj.ID
				proj.Deployment.Status = "uploading"
				proj.Deployment.Phase = "uploading"
			}
			return nil
		}); err != nil {
			registry.mu.Lock()
			if current := registry.projects[id]; current != nil && current.Deployment != nil && current.Deployment.OperationID == operation.OperationID {
				current.Deployment.Status = "unknown"
				current.Deployment.Error = "provider project was created but its identity could not be saved; uploads stopped"
				current.Revision++
			}
			registry.mu.Unlock()
			return nil, &vercel.ProjectCreationError{Err: fmt.Errorf("project %s created but ID could not be persisted; uploads stopped: %w", createdProj.ID, err)}
		}
	} else {
		if err := changeProject(id, func(proj *Project) error {
			if proj.Deployment == nil || proj.Deployment.OperationID != operation.OperationID {
				return fmt.Errorf("deployment operation was replaced")
			}
			if proj.Deployment != nil {
				proj.Deployment.Status = "uploading"
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("persist upload intent: %w", err)
		}
	}

	// 4. Streamed file entries backed by the leased artifact (no whole-artifact memory loading)
	entries := make([]vercel.StaticFileEntry, len(meta.Files))
	for i, f := range meta.Files {
		filePath := f.Path
		fileSize := f.Size
		entries[i] = vercel.StaticFileEntry{
			Path: filePath,
			Size: fileSize,
			Open: func() (io.ReadCloser, error) {
				file, _, err := lease.Open(filePath)
				return file, err
			},
		}
	}

	// 5. Upload streamed files and create deployment with manifest references
	deployOpts := vercel.StaticStreamedDeploymentOptions{
		Token:      snap.Token,
		ProjectID:  providerProjectID,
		TeamID:     snap.Preparation.ProviderTeamID,
		Name:       providerProjectName,
		Target:     snap.Preparation.Target,
		SPARouting: snap.SPARouting,
		Files:      entries,
		Meta: map[string]string{
			"localcloud_op_id":       operation.OperationID,
			"localcloud_app_id":      id,
			"localcloud_artifact_id": snap.ArtifactID,
		},
	}
	res, err := client.DeployStaticStreamed(ctx, deployOpts)
	if err != nil {
		var creationErr *vercel.DeploymentCreationError
		failureStatus := "failed"
		if errors.As(err, &creationErr) {
			failureStatus = "unknown"
		}
		_ = FinishFrontendDeployment(id, operation.OperationID, "", "", failureStatus, err.Error())
		return nil, err
	}

	depID := res.DeploymentID
	depURL := res.DeploymentURL
	status := "syncing"
	if res.Status == "READY" {
		status = "deployed"
	} else if res.Status == "ERROR" || res.Status == "CANCELED" {
		status = "failed"
	}

	// Persist artifact ID in deployment journal
	_ = changeProject(id, func(proj *Project) error {
		if proj.Deployment != nil {
			proj.Deployment.ArtifactID = snap.ArtifactID
		}
		return nil
	})

	if err := FinishFrontendDeployment(id, operation.OperationID, depID, depURL, status, ""); err != nil {
		return nil, fmt.Errorf("deployment created (%s) but failed to persist locally: %w", depID, err)
	}

	return &vercel.SyncResult{
		DeploymentID:  depID,
		DeploymentURL: depURL,
		Status:        res.Status,
	}, nil
}

// RecoverFrontendDeployment performs remote reconciliation of an unconfirmed or in-progress deployment.
func RecoverFrontendDeployment(ctx context.Context, id, operationID string, secretResolver func(service, account string) (string, error), client *vercel.VercelClient) (*FrontendDeployment, error) {
	p, err := SnapshotProject(id)
	if err != nil {
		return nil, err
	}
	if p.Deployment == nil || p.Deployment.OperationID != operationID {
		return nil, fmt.Errorf("operation does not belong to the current project deployment journal")
	}
	if p.Config.Frontend == nil {
		return nil, fmt.Errorf("no frontend connection configured")
	}
	if p.Deployment.TeamID != "" && p.Deployment.TeamID != p.Config.Frontend.TeamID {
		return nil, fmt.Errorf("provider team changed; recovery invalid for different team")
	}
	if p.Deployment.ProjectID != "" && p.Deployment.ProjectID != p.Config.Frontend.ProjectID {
		return nil, fmt.Errorf("provider project changed; recovery invalid for different project")
	}

	token, err := secretResolver("provider.vercel", p.Config.Frontend.ConnectionID)
	if err != nil {
		return nil, fmt.Errorf("Vercel credentials unavailable: %w", err)
	}

	// Case 1: ID is already known
	if p.Deployment.DeploymentID != "" {
		state, err := client.GetDeploymentStatus(ctx, token, p.Deployment.DeploymentID, p.Config.Frontend.TeamID)
		if err != nil {
			return nil, err
		}
		status := "syncing"
		if state.ReadyState == "READY" {
			status = "deployed"
		} else if state.ReadyState == "ERROR" || state.ReadyState == "CANCELED" {
			status = "failed"
		}
		_ = FinishFrontendDeployment(id, operationID, p.Deployment.DeploymentID, state.URL, status, "")
		updated, _ := SnapshotProject(id)
		if updated != nil {
			return updated.Deployment, nil
		}
		return p.Deployment, nil
	}

	// Case 2: DeploymentID is missing (timed out / lost response during creation)
	var src vercel.GitSource
	branch := ""
	if p.Config.VercelDelivery == nil || p.Config.VercelDelivery.DeliveryMode != VercelDeliveryStatic {
		if err := json.Unmarshal([]byte(p.Deployment.SourceIdentity), &src); err != nil || src.Type == "" || src.Ref == "" {
			return nil, fmt.Errorf("recovery journal lacks verified Git source identity; outcome remains unknown")
		}
		branch = src.Ref
	}

	createdAt, err := time.Parse(time.RFC3339, p.Deployment.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("recovery journal lacks a valid creation time")
	}
	match, err := vercel.ReconcileRemoteDeployment(ctx, client, vercel.ReconcileOptions{
		Token:             token,
		ProviderProjectID: p.Config.Frontend.ProjectID,
		ProviderTeamID:    p.Config.Frontend.TeamID,
		OperationID:       operationID,
		LocalProjectID:    id,
		Target:            string(p.Config.Frontend.Target),
		Branch:            branch,
		Source:            src,
		CreatedAt:         createdAt,
		ArtifactID:        p.Deployment.ArtifactID,
	})
	if err != nil {
		_ = changeProject(id, func(proj *Project) error {
			if proj.Deployment != nil && proj.Deployment.OperationID == operationID {
				proj.Deployment.Status = "unknown"
				proj.Deployment.Error = err.Error()
			}
			return nil
		})
		return nil, err
	}

	depID := match.DeploymentID()
	depURL := match.URL
	status := "syncing"
	if match.ReadyState == "READY" {
		status = "deployed"
	} else if match.ReadyState == "ERROR" || match.ReadyState == "CANCELED" {
		status = "failed"
	}

	if err := FinishFrontendDeployment(id, operationID, depID, depURL, status, ""); err != nil {
		return nil, err
	}
	updated, err := SnapshotProject(id)
	if err != nil {
		return nil, err
	}
	return updated.Deployment, nil
}
