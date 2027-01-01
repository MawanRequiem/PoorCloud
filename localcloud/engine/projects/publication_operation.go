package projects

import (
	"context"
	"fmt"
	"time"

	"localcloud/engine/operations"
	"localcloud/engine/tunnel"
)

// PublishApplicationOperation is explicit permission to start public ingress.
// Admission spans startup and readiness, but the application owns its lifetime.
func PublishApplicationOperation(projectID string, expectedRevision int64, cb ApplicationCallbacks) (operations.OperationState, error) {
	token, err := AcquireProjectAdmission(projectID, "publication")
	if err != nil {
		return operations.OperationState{}, err
	}
	p, err := SnapshotProject(projectID)
	if err == nil && expectedRevision != p.ConfigRevision {
		err = fmt.Errorf("settings changed; reload before publishing")
	}
	if err == nil && p.Config.Publishing.Mode == PublishingModeOff {
		err = fmt.Errorf("choose a publishing mode in project settings first")
	}
	if err == nil && (p.stopDone != nil || p.ProcessStatus == "stopping") {
		err = fmt.Errorf("application is stopping")
	}
	if err == nil && (p.PublishingStatus == "connected" || p.PublishingStatus == "connecting" || p.PublishingStatus == "reconnecting") {
		err = fmt.Errorf("publication is already active")
	}
	if err == nil && cb.ConfirmHostWarning == nil && p.ProcessStatus != "running" && p.ProcessStatus != "partial" {
		err = checkHostAllocation("", nil, nil)
	}
	if err != nil {
		token.Release()
		return operations.OperationState{}, err
	}
	handle, err := projectOperations.Start(operations.StartOperation{Kind: "application-publish", ProjectID: projectID, ConfigRevision: p.ConfigRevision, Phase: "starting", ParentContext: getRootContext()})
	if err != nil {
		token.Release()
		return operations.OperationState{}, err
	}
	go func() {
		defer token.Release()
		err := publishApplicationAdmitted(handle, p, normalizeApplicationCallbacks(cb))
		if err != nil {
			_ = handle.Finish(operationStatus(handle, err), "publication_failed", err.Error())
			return
		}
		_ = handle.Finish(operations.StatusSucceeded, "", "")
	}()
	return handle.Snapshot(), nil
}

func publishApplicationAdmitted(handle *operations.Handle, initial *Project, cb ApplicationCallbacks) error {
	id := initial.ProjectID
	if initial.ProcessStatus != "running" && initial.ProcessStatus != "partial" {
		if err := startApplicationAdmitted(id, initial.ConfigRevision, cb, handle.Context(), true); err != nil {
			return err
		}
	}
	p, err := SnapshotProject(id)
	if err != nil {
		return err
	}
	if p.Ctx == nil || p.Ctx.Err() != nil || handle.Context().Err() != nil {
		return fmt.Errorf("application was stopped before publishing")
	}
	handle.SetRunID(p.RunID)
	handle.SetPhase("public-readiness")
	if p.publishingCancel == nil {
		backend, _, _, err := applicationServices(p.Config)
		if err != nil {
			return err
		}
		if backend != nil && !managedServiceAvailable(id, p.RunID, backend.ServiceID) {
			return fmt.Errorf("start a healthy backend before publishing")
		}
		ready := make(chan struct{}, 1)
		ready <- struct{}{}
		if err := startApplicationPublishing(id, p.RunID, ready, cb); err != nil {
			return err
		}
		p, err = SnapshotProject(id)
		if err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(handle.Context(), 60*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			stopPublicationOwner(id, p.RunID, p.PublicationGeneration)
			return err
		}
		current, err := SnapshotProject(id)
		if err != nil {
			return err
		}
		if current.RunID != p.RunID || current.PublicationGeneration != p.PublicationGeneration || current.publishingCancel == nil {
			return fmt.Errorf("publication was stopped or replaced")
		}
		if current.PublishingStatus == "connected" && current.TunnelURL != "" {
			return nil
		}
		if current.PublishingStatus == "failed" {
			return fmt.Errorf("publication failed; inspect connector diagnostics")
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

func stopPublicationOwner(id, runID string, generation int64) {
	registry.mu.Lock()
	p := registry.projects[id]
	if p == nil || p.RunID != runID || p.PublicationGeneration != generation {
		registry.mu.Unlock()
		return
	}
	cancel := p.publishingCancel
	p.publishingCancel = nil
	revokePublicationEndpointLocked(p)
	p.PublishingStatus, p.TunnelStatus = "stopped", "DISCONNECTED"
	p.PublicationGeneration++
	p.Revision++
	registry.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	tunnel.StopTunnelForGeneration(id, generation)
}

func buildPublicationFrontend(ctx context.Context, id string, frontend ServiceConfig, revision int64) error {
	owner, err := SnapshotProject(id)
	if err != nil {
		return err
	}
	state, err := BuildService(id, frontend.ServiceID, revision)
	if err != nil {
		return err
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		current, snapshotErr := SnapshotProject(id)
		if ctx.Err() != nil || snapshotErr != nil || current.RunID != owner.RunID || current.PublicationGeneration != owner.PublicationGeneration || current.PublishingStatus != "connected" {
			_ = CancelProjectOperation(state.ID)
			cancelProjectBuilds(id, 10*time.Second)
			return fmt.Errorf("frontend build canceled because application or public endpoint stopped or changed")
		}
		state, err = GetProjectOperation(state.ID)
		if err != nil {
			return err
		}
		if state.Status == string(operations.StatusSucceeded) {
			return nil
		}
		if state.Status != string(operations.StatusRunning) {
			return fmt.Errorf("frontend build failed: %s", state.Message)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}
