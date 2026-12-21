package main

import (
	"context"
	"errors"
	"fmt"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"localcloud/engine/keyring"
	"localcloud/engine/projects"
	"localcloud/engine/vercel"
	"time"
)

type frontendSync struct {
	cancel  context.CancelFunc
	pending bool
}

func (a *App) finishSync(id string, worker *frontendSync, ctx context.Context) {
	a.syncMu.Lock()
	pending := worker.pending && ctx.Err() == nil && a.syncs[id] == worker
	worker.cancel()
	if a.syncs[id] == worker {
		delete(a.syncs, id)
	}
	a.syncMu.Unlock()
	if pending {
		p, err := projects.SnapshotProject(id)
		if err == nil && (p.Deployment == nil || (p.Deployment.Status != "syncing" && p.Deployment.Status != "unknown")) {
			go a.autoSync(id)
		}
	}
}

func (a *App) cancelFrontendSync(id string) {
	a.syncMu.Lock()
	defer a.syncMu.Unlock()
	if op := a.syncs[id]; op != nil {
		op.cancel()
	}
}

func (a *App) SyncFrontendDeployment(id string) (*vercel.SyncResult, error) {
	return a.syncFrontend(id, false)
}

func (a *App) syncFrontend(id string, automatic bool) (*vercel.SyncResult, error) {
	ctx, cancel := context.WithCancel(a.appContext())
	worker := &frontendSync{cancel: cancel}
	a.syncMu.Lock()
	if a.syncs == nil {
		a.syncs = make(map[string]*frontendSync)
	}
	if active := a.syncs[id]; active != nil {
		if automatic {
			active.pending = true
			a.syncMu.Unlock()
			cancel()
			return nil, nil
		}
		a.syncMu.Unlock()
		cancel()
		return nil, fmt.Errorf("a deployment check is already running")
	}
	a.syncs[id] = worker
	a.syncMu.Unlock()
	cleanup := func() { a.finishSync(id, worker, ctx) }
	background := false
	defer func() {
		if !background {
			cleanup()
		}
	}()
	p, err := projects.SnapshotProject(id)
	if err != nil {
		return nil, err
	}
	if p.Config.Frontend == nil {
		return nil, fmt.Errorf("select a frontend connection")
	}
	f := *p.Config.Frontend
	expected := autoEndpoint(p)
	if automatic && expected == "" {
		return nil, nil
	}
	revision := p.ConfigRevision

	// Existing nonterminal IDs can be checked even while the backend is stopped.
	resuming := p.Deployment != nil && p.Deployment.DeploymentID != "" && (p.Deployment.Status == "syncing" || p.Deployment.Status == "unknown")
	backendURL := ""
	if !resuming {
		if p.Config.BackendEndpoint != nil && p.Config.BackendEndpoint.Mode == projects.EndpointModeLocal {
			_, err = frontendBackendURL(p)
			return nil, err
		}
		if _, err = projects.CheckPublicBackend(ctx, id, p.ConfigRevision); err != nil {
			return nil, err
		}
		p, err = projects.SnapshotProject(id)
		if err != nil {
			return nil, err
		}
		if p.ConfigRevision != revision || automatic && autoEndpoint(p) != expected {
			return nil, fmt.Errorf("backend or settings changed during sync")
		}
		backendURL, err = frontendBackendURL(p)
		if err != nil {
			return nil, err
		}
	}
	token, err := keyring.GetSecret("provider.vercel", f.ConnectionID)
	if err != nil {
		return nil, fmt.Errorf("Vercel connection unavailable: %w", err)
	}
	operation, err := projects.BeginFrontendDeploymentAt(id, revision)
	if err != nil {
		return nil, err
	}
	client := vercel.NewVercelClient("", nil)
	result := &vercel.SyncResult{DeploymentID: operation.DeploymentID, DeploymentURL: operation.URL, Status: "QUEUED"}
	finish := func(status, message string) error {
		if err := projects.FinishFrontendDeployment(id, operation.OperationID, result.DeploymentID, result.DeploymentURL, status, message); err != nil {
			return err
		}
		wailsRuntime.EventsEmit(a.appContext(), "frontend-status", map[string]interface{}{"projectID": id, "operationID": operation.OperationID, "deploymentID": result.DeploymentID, "deploymentURL": result.DeploymentURL, "status": status, "readyState": result.Status, "error": message})
		return nil
	}
	if operation.DeploymentID == "" {
		envKey := f.EnvKey
		guard := func() error {
			current, e := projects.SnapshotProject(id)
			if e != nil {
				return e
			}
			if current.ConfigRevision != revision || current.RunID != p.RunID || current.EndpointGeneration != p.EndpointGeneration || current.PublicationGeneration != p.PublicationGeneration || automatic && autoEndpoint(current) != expected {
				return fmt.Errorf("backend or settings changed; deployment stopped")
			}
			return ctx.Err()
		}
		result, err = vercel.SyncFrontend(ctx, client, vercel.SyncOptions{BeforeWrite: guard, Token: token, ProjectID: f.ProjectID, TeamID: f.TeamID, EnvKey: envKey, BackendURL: backendURL, Target: string(f.Target), GitBranch: f.Branch})
		if err != nil {
			result = &vercel.SyncResult{}
			// A transport error during creation may have committed remotely. Never blindly retry.
			var creation *vercel.DeploymentCreationError
			failureStatus := "failed"
			if errors.As(err, &creation) {
				failureStatus = "unknown"
			}
			_ = finish(failureStatus, err.Error())
			return nil, err
		}
	}
	if automatic && resuming && !deploymentMatches(p, expected) {
		a.syncMu.Lock()
		worker.pending = true
		a.syncMu.Unlock()
	}
	status := deploymentState(result.Status)
	if err := finish(status, ""); err != nil {
		return nil, err
	}
	copyResult := *result
	if status == "syncing" {
		background = true
		go a.pollDeploymentStatus(ctx, id, f.ConnectionID, f.TeamID, operation.OperationID, result.DeploymentID, cleanup, client)
	}
	return &copyResult, nil
}

func (a *App) pollDeploymentStatus(ctx context.Context, projectID, connectionID, teamID, operationID, deploymentID string, cleanup func(), client *vercel.VercelClient) {
	defer cleanup()
	pollCtx, stop := context.WithTimeout(ctx, 10*time.Minute)
	defer stop()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	token, err := keyring.GetSecret("provider.vercel", connectionID)
	if err != nil {
		return
	}

	for {
		select {
		case <-pollCtx.Done():
			message := "Stopped checking after 10 minutes; deployment may continue on Vercel."
			_ = projects.FinishFrontendDeployment(projectID, operationID, deploymentID, "", "syncing", message)
			wailsRuntime.EventsEmit(a.appContext(), "frontend-status", map[string]interface{}{
				"projectID":    projectID,
				"operationID":  operationID,
				"deploymentID": deploymentID,
				"status":       "syncing",
				"error":        message,
			})
			return
		case <-ticker.C:
			state, e := client.GetDeploymentStatus(pollCtx, token, deploymentID, teamID)
			if e != nil {
				continue
			}
			status := deploymentState(state.ReadyState)
			if status != "syncing" {
				_ = projects.FinishFrontendDeployment(projectID, operationID, deploymentID, state.URL, status, "")
				wailsRuntime.EventsEmit(a.appContext(), "frontend-status", map[string]interface{}{
					"projectID":     projectID,
					"operationID":   operationID,
					"deploymentID":  deploymentID,
					"deploymentURL": state.URL,
					"status":        status,
					"readyState":    state.ReadyState,
				})
				return
			}
		}
	}
}

// ListVercelProjects fetches a paginated page of projects scoped to the given team.
func (a *App) ListVercelProjects(connectionID, teamID string, limit int, until, since int64) (*vercel.VercelProjectsResponse, error) {
	token, err := keyring.GetSecret("provider.vercel", connectionID)
	if err != nil {
		return nil, fmt.Errorf("Vercel connection unavailable: %w", err)
	}
	client := vercel.NewVercelClient("", nil)
	return client.ListProjects(a.appContext(), token, teamID, limit, until, since)
}

// PrepareVercelDeployment implements read-only preparation for a Git-linked deployment.
func (a *App) PrepareVercelDeployment(id string, expectedRevision int64) (*vercel.DeploymentPreparation, error) {
	client := vercel.NewVercelClient("", nil)
	return projects.PrepareVercelDeployment(a.appContext(), id, expectedRevision, keyring.GetSecret, client)
}

// DeployFrontend executes deployment using an approved preparation ID.
func (a *App) DeployFrontend(id, preparationID string) (*vercel.SyncResult, error) {
	ctx, cancel := context.WithCancel(a.appContext())
	worker := &frontendSync{cancel: cancel}
	a.syncMu.Lock()
	if a.syncs == nil {
		a.syncs = make(map[string]*frontendSync)
	}
	if a.syncs[id] != nil {
		a.syncMu.Unlock()
		cancel()
		return nil, fmt.Errorf("a deployment operation is already running for this project")
	}
	a.syncs[id] = worker
	a.syncMu.Unlock()

	cleanup := func() { a.finishSync(id, worker, ctx) }
	background := false
	defer func() {
		if !background {
			cleanup()
		}
	}()

	client := vercel.NewVercelClient("", nil)
	result, err := projects.DeployFrontend(ctx, id, preparationID, keyring.GetSecret, client)
	if err != nil {
		status := "failed"
		var projectCreation *vercel.ProjectCreationError
		var deploymentCreation *vercel.DeploymentCreationError
		if errors.As(err, &projectCreation) || errors.As(err, &deploymentCreation) {
			status = "unknown"
		}
		wailsRuntime.EventsEmit(a.appContext(), "frontend-status", map[string]interface{}{
			"projectID": id,
			"status":    status,
			"error":     err.Error(),
		})
		return nil, err
	}

	p, _ := projects.SnapshotProject(id)
	operationID := ""
	teamID := ""
	connectionID := ""
	if p != nil && p.Deployment != nil {
		operationID = p.Deployment.OperationID
	}
	if p != nil && p.Config.Frontend != nil {
		teamID = p.Config.Frontend.TeamID
		connectionID = p.Config.Frontend.ConnectionID
	}

	wailsRuntime.EventsEmit(a.appContext(), "frontend-status", map[string]interface{}{
		"projectID":     id,
		"operationID":   operationID,
		"deploymentID":  result.DeploymentID,
		"deploymentURL": result.DeploymentURL,
		"status":        deploymentState(result.Status),
		"readyState":    result.Status,
	})

	if deploymentState(result.Status) == "syncing" {
		background = true
		go a.pollDeploymentStatus(ctx, id, connectionID, teamID, operationID, result.DeploymentID, cleanup, client)
	}

	return result, nil
}

// RecoverFrontendDeployment performs remote reconciliation for an unconfirmed deployment.
func (a *App) RecoverFrontendDeployment(id, operationID string) (*projects.FrontendDeployment, error) {
	client := vercel.NewVercelClient("", nil)
	return projects.RecoverFrontendDeployment(a.appContext(), id, operationID, keyring.GetSecret, client)
}

// CancelFrontendOperation stops local polling and marks checking stopped without provider cancellation.
func (a *App) CancelFrontendOperation(id string) error {
	a.syncMu.Lock()
	op := a.syncs[id]
	if op != nil {
		op.cancel()
		delete(a.syncs, id)
	}
	a.syncMu.Unlock()

	p, err := projects.SnapshotProject(id)
	if err != nil {
		return err
	}
	if p.Deployment != nil && p.Deployment.DeploymentID != "" {
		message := "Stopped checking; deployment may continue on Vercel."
		_ = projects.FinishFrontendDeployment(id, p.Deployment.OperationID, p.Deployment.DeploymentID, p.Deployment.URL, "syncing", message)
		wailsRuntime.EventsEmit(a.appContext(), "frontend-status", map[string]interface{}{
			"projectID":     id,
			"operationID":   p.Deployment.OperationID,
			"deploymentID":  p.Deployment.DeploymentID,
			"deploymentURL": p.Deployment.URL,
			"status":        "syncing",
			"error":         message,
		})
	}
	return nil
}

// Recovering an existing deployment does not require a live backend. A new
// deployment must use the selected endpoint mode and current tunnel readiness.
func frontendBackendURL(p *projects.Project) (string, error) {
	return projects.FrontendBackendURL(p)
}

func deploymentState(state string) string {
	switch state {
	case "READY":
		return "deployed"
	case "ERROR", "CANCELED":
		return "failed"
	default:
		return "syncing"
	}
}

func (a *App) GetFrontendDeploymentStatus(id, deploymentID string) (*vercel.VercelDeploymentStatus, error) {
	p, err := projects.SnapshotProject(id)
	if err != nil {
		return nil, err
	}
	if p.Config.Frontend == nil || p.Deployment == nil || p.Deployment.DeploymentID != deploymentID {
		return nil, fmt.Errorf("deployment does not belong to the current project link")
	}
	token, err := keyring.GetSecret("provider.vercel", p.Config.Frontend.ConnectionID)
	if err != nil {
		return nil, err
	}
	return vercel.NewVercelClient("", nil).GetDeploymentStatus(a.appContext(), token, deploymentID, p.Config.Frontend.TeamID)
}

// PrepareVercelStaticDeployment prepares a static frontend deployment using an owned static artifact.
func (a *App) PrepareVercelStaticDeployment(id string, expectedRevision int64) (*vercel.DeploymentPreparation, error) {
	client := vercel.NewVercelClient("", nil)
	return projects.PrepareVercelStaticDeployment(a.appContext(), id, expectedRevision, keyring.GetSecret, client)
}

// ListDeploymentTombstones returns all preserved unresolved deployment journals from removed projects.
func (a *App) ListDeploymentTombstones() ([]projects.DeploymentTombstone, error) {
	return projects.ListDeploymentTombstones()
}

// DismissDeploymentTombstone dismisses a tombstoned unresolved deployment journal.
func (a *App) DismissDeploymentTombstone(projectID string) error {
	return projects.DismissDeploymentTombstone(projectID)
}
