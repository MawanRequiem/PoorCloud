package main

import (
	"localcloud/engine/operations"
	"localcloud/engine/runtimes"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"localcloud/engine/projects"
)

// ListRuntimeCatalog returns all checked-in catalog entries with their host availability,
// installation status, disk sizes, and lease status.
func (a *App) ListRuntimeCatalog() ([]runtimes.RuntimeStatus, error) {
	mgr, err := runtimes.GetDefaultManager()
	if err != nil {
		return nil, err
	}
	return mgr.ListRuntimeCatalog(), nil
}

// ListRuntimeCandidates searches system PATH for available runtimes using bounded, scrubbed probes.
func (a *App) ListRuntimeCandidates() []runtimes.SystemCandidate {
	return runtimes.ListRuntimeCandidates(a.appContext())
}

// InstallRuntime starts installation of a verified catalog runtime under global operation admission.
func (a *App) InstallRuntime(catalogID string) (*operations.OperationState, error) {
	state, err := projects.InstallRuntimeOperation(catalogID, func(state operations.OperationState) {
		if a.ctx != nil {
			wailsRuntime.EventsEmit(a.ctx, "runtime-operation", state)
		}
	})
	return &state, err
}

// RemoveManagedRuntime removes an installed runtime. Rejects removal if active leases exist.
func (a *App) RemoveManagedRuntime(catalogID string) error {
	mgr, err := runtimes.GetDefaultManager()
	if err != nil {
		return err
	}
	return mgr.RemoveManagedRuntime(catalogID)
}
