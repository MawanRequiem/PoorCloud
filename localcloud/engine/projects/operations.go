package projects

import (
	"context"
	"fmt"
	"sync/atomic"

	"localcloud/engine/operations"
	"localcloud/engine/runtimes"
	"localcloud/engine/tunnel"
)

var projectOperations = operations.NewManager()
var runtimeInstallationActive atomic.Bool

func InstallConnectorOperation() (operations.OperationState, error) {
	if !runtimeInstallationActive.CompareAndSwap(false, true) {
		return operations.OperationState{}, fmt.Errorf("connector installation is already active")
	}
	handle, err := projectOperations.Start(operations.StartOperation{Kind: "connector-install", Phase: "downloading", ParentContext: getRootContext()})
	if err != nil {
		runtimeInstallationActive.Store(false)
		return operations.OperationState{}, err
	}
	go func() {
		defer runtimeInstallationActive.Store(false)
		_, err := tunnel.InstallCloudflared(handle.Context(), nil)
		if err != nil {
			_ = handle.Finish(operationStatus(handle, err), "install_failed", err.Error())
			return
		}
		_ = handle.Finish(operations.StatusSucceeded, "", "")
	}()
	return handle.Snapshot(), nil
}

func InstallRuntimeOperation(catalogID string, onComplete func(operations.OperationState)) (operations.OperationState, error) {
	entry, err := runtimes.LookupCatalog(catalogID)
	if err != nil {
		return operations.OperationState{}, err
	}
	if !entry.IsSupportedOnHost() {
		return operations.OperationState{}, fmt.Errorf("runtime %s is unsupported on this host", catalogID)
	}
	mgr, err := runtimes.GetDefaultManager()
	if err != nil {
		return operations.OperationState{}, err
	}
	if !runtimeInstallationActive.CompareAndSwap(false, true) {
		return operations.OperationState{}, fmt.Errorf("a runtime installation is already active")
	}
	handle, err := projectOperations.Start(operations.StartOperation{Kind: "install_runtime", Phase: "installing", RuntimeSource: "managed", RuntimeCatalogID: catalogID, ParentContext: getRootContext()})
	if err != nil {
		runtimeInstallationActive.Store(false)
		return operations.OperationState{}, err
	}
	go func() {
		_, err := mgr.InstallRuntime(handle.Context(), catalogID)
		status, code, message := operations.StatusSucceeded, "", ""
		if err != nil {
			status, code, message = operationStatus(handle, err), "install_failed", err.Error()
		}
		runtimeInstallationActive.Store(false)
		_ = handle.Finish(status, code, message)
		if onComplete != nil {
			onComplete(handle.Snapshot())
		}
	}()
	return handle.Snapshot(), nil
}

func WaitForProjectOperation(ctx context.Context, operationID string) error {
	return projectOperations.Wait(ctx, operationID)
}

func GetProjectOperation(operationID string) (operations.OperationState, error) {
	return projectOperations.Get(operationID)
}

func CancelProjectOperation(operationID string) error {
	return projectOperations.Cancel(operationID)
}

func StartApplicationOperation(projectID string, expectedRevision int64, cb ApplicationCallbacks) (operations.OperationState, error) {
	project, err := SnapshotProject(projectID)
	if err != nil {
		return operations.OperationState{}, err
	}
	if expectedRevision != 0 && project.ConfigRevision != expectedRevision {
		return operations.OperationState{}, fmt.Errorf("settings changed elsewhere; reload before starting")
	}
	handle, err := projectOperations.Start(operations.StartOperation{
		Kind: "application-start", ProjectID: projectID, ConfigRevision: project.ConfigRevision,
		Phase: "starting", ParentContext: getRootContext(),
	})
	if err != nil {
		return operations.OperationState{}, err
	}
	go func() {
		if err := startApplication(projectID, expectedRevision, cb, handle.Context()); err != nil {
			_ = handle.Finish(operationStatus(handle, err), "start_failed", err.Error())
			return
		}
		_ = handle.Finish(operations.StatusSucceeded, "", "")
	}()
	return handle.Snapshot(), nil
}

func StartServiceOperation(projectID, serviceID string, expectedRevision int64, cb ApplicationCallbacks) (operations.OperationState, error) {
	project, err := SnapshotProject(projectID)
	if err != nil {
		return operations.OperationState{}, err
	}
	if expectedRevision != 0 && project.ConfigRevision != expectedRevision {
		return operations.OperationState{}, fmt.Errorf("settings changed elsewhere; reload before starting")
	}
	handle, err := projectOperations.Start(operations.StartOperation{
		Kind: "service-start", ProjectID: projectID, ServiceID: serviceID,
		ConfigRevision: project.ConfigRevision, Phase: "starting", ParentContext: getRootContext(),
	})
	if err != nil {
		return operations.OperationState{}, err
	}
	go func() {
		if err := startService(projectID, serviceID, expectedRevision, cb, handle.Context()); err != nil {
			_ = handle.Finish(operationStatus(handle, err), "start_failed", err.Error())
			return
		}
		_ = handle.Finish(operations.StatusSucceeded, "", "")
	}()
	return handle.Snapshot(), nil
}

func operationStatus(handle *operations.Handle, err error) operations.Status {
	if handle.Context().Err() != nil {
		return operations.StatusCanceled
	}
	_ = err
	return operations.StatusFailed
}
