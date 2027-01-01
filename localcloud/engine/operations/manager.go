package operations

import (
	"context"
	"fmt"
	"sync"

	"github.com/google/uuid"
)

const maxTerminalOperations = 100

type Status string

const (
	StatusRunning   Status = "running"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusCanceled  Status = "canceled"
	StatusUnknown   Status = "unknown"
)

type OperationState struct {
	ID                 string `json:"id"`
	Kind               string `json:"kind"`
	ProjectID          string `json:"projectID,omitempty"`
	ServiceID          string `json:"serviceID,omitempty"`
	ConfigRevision     int64  `json:"configRevision,omitempty"`
	EndpointSnapshot   string `json:"endpointSnapshot,omitempty"`
	EndpointGeneration int64  `json:"endpointGeneration,omitempty"`
	RuntimeSource      string `json:"runtimeSource,omitempty"`
	RuntimeCatalogID   string `json:"runtimeCatalogID,omitempty"`
	Purpose            string `json:"purpose,omitempty"`
	RunID              string `json:"runID,omitempty"`
	Phase              string `json:"phase"`
	Status             string `json:"status"`
	ArtifactID         string `json:"artifactID,omitempty"`
	DeploymentID       string `json:"deploymentID,omitempty"`
	ErrorCode          string `json:"errorCode,omitempty"`
	Message            string `json:"message,omitempty"`
}

type StartOperation struct {
	Kind               string
	ProjectID          string
	ServiceID          string
	ConfigRevision     int64
	EndpointSnapshot   string
	EndpointGeneration int64
	RuntimeSource      string
	RuntimeCatalogID   string
	Purpose            string
	RunID              string
	Phase              string
	ParentContext      context.Context
}

type Handle struct {
	manager  *Manager
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	finished bool

	mu    sync.RWMutex
	state OperationState
}

type Manager struct {
	mu         sync.RWMutex
	operations map[string]*Handle
	terminal   []*Handle
}

func NewManager() *Manager {
	return &Manager{operations: make(map[string]*Handle)}
}

func (manager *Manager) Start(input StartOperation) (*Handle, error) {
	if input.Kind == "" {
		return nil, fmt.Errorf("operation kind is required")
	}
	if input.Phase == "" {
		input.Phase = "validating"
	}
	parent := input.ParentContext
	if parent == nil {
		parent = context.Background()
	}
	operationContext, cancel := context.WithCancel(parent)
	handle := &Handle{
		manager: manager,
		ctx:     operationContext,
		cancel:  cancel,
		done:    make(chan struct{}),
		state: OperationState{
			ID:                 uuid.NewString(),
			Kind:               input.Kind,
			ProjectID:          input.ProjectID,
			ServiceID:          input.ServiceID,
			ConfigRevision:     input.ConfigRevision,
			EndpointSnapshot:   input.EndpointSnapshot,
			EndpointGeneration: input.EndpointGeneration,
			RuntimeSource:      input.RuntimeSource,
			RuntimeCatalogID:   input.RuntimeCatalogID,
			Purpose:            input.Purpose,
			RunID:              input.RunID,
			Phase:              input.Phase,
			Status:             string(StatusRunning),
		},
	}
	manager.mu.Lock()
	manager.operations[handle.state.ID] = handle
	manager.mu.Unlock()
	return handle, nil
}

func (manager *Manager) Get(operationID string) (OperationState, error) {
	manager.mu.RLock()
	handle := manager.operations[operationID]
	manager.mu.RUnlock()
	if handle == nil {
		return OperationState{}, fmt.Errorf("operation %s not found", operationID)
	}
	return handle.Snapshot(), nil
}

// Wait returns the terminal result or cancels work when its waiter is canceled.
func (manager *Manager) Wait(ctx context.Context, operationID string) error {
	manager.mu.RLock()
	handle := manager.operations[operationID]
	manager.mu.RUnlock()
	if handle == nil {
		return fmt.Errorf("operation %s not found", operationID)
	}
	select {
	case <-ctx.Done():
		handle.Cancel()
		return ctx.Err()
	case <-handle.Done():
		state := handle.Snapshot()
		if state.Status == string(StatusSucceeded) {
			return nil
		}
		return fmt.Errorf("operation %s: %s", state.Status, state.Message)
	}
}

func (manager *Manager) Cancel(operationID string) error {
	manager.mu.RLock()
	handle := manager.operations[operationID]
	manager.mu.RUnlock()
	if handle == nil {
		return fmt.Errorf("operation %s not found", operationID)
	}
	handle.Cancel()
	return nil
}

func (handle *Handle) Snapshot() OperationState {
	handle.mu.RLock()
	defer handle.mu.RUnlock()
	return handle.state
}

func (handle *Handle) Context() context.Context {
	return handle.context()
}

func (handle *Handle) context() context.Context {
	handle.mu.RLock()
	defer handle.mu.RUnlock()
	return handle.ctx
}

func (handle *Handle) Done() <-chan struct{} {
	return handle.done
}

func (handle *Handle) Cancel() {
	handle.mu.RLock()
	cancel := handle.cancel
	handle.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
}

func (handle *Handle) SetPhase(phase string) {
	if phase == "" {
		return
	}
	handle.mu.Lock()
	if !handle.finished {
		handle.state.Phase = phase
	}
	handle.mu.Unlock()
}

func (handle *Handle) SetRunID(runID string) {
	handle.mu.Lock()
	if !handle.finished {
		handle.state.RunID = runID
	}
	handle.mu.Unlock()
}

func (handle *Handle) SetArtifactID(artifactID string) {
	handle.mu.Lock()
	if !handle.finished {
		handle.state.ArtifactID = artifactID
	}
	handle.mu.Unlock()
}

func (handle *Handle) SetDeploymentID(deploymentID string) {
	handle.mu.Lock()
	if !handle.finished {
		handle.state.DeploymentID = deploymentID
	}
	handle.mu.Unlock()
}

func (handle *Handle) Finish(status Status, errorCode, message string) error {
	switch status {
	case StatusSucceeded, StatusFailed, StatusCanceled, StatusUnknown:
	default:
		return fmt.Errorf("invalid terminal operation status %q", status)
	}
	handle.mu.Lock()
	if handle.finished {
		handle.mu.Unlock()
		return fmt.Errorf("operation %s already finished", handle.state.ID)
	}
	handle.finished = true
	handle.state.Status = string(status)
	handle.state.ErrorCode = errorCode
	handle.state.Message = message
	if handle.cancel != nil {
		handle.cancel()
	}
	handle.mu.Unlock()

	handle.manager.mu.Lock()
	handle.manager.terminal = append(handle.manager.terminal, handle)
	handle.manager.pruneTerminalLocked()
	handle.manager.mu.Unlock()
	close(handle.done)
	return nil
}

func (manager *Manager) pruneTerminalLocked() {
	for len(manager.terminal) > maxTerminalOperations {
		for index, handle := range manager.terminal {
			if handle.Snapshot().Status != string(StatusUnknown) {
				delete(manager.operations, handle.Snapshot().ID)
				manager.terminal = append(manager.terminal[:index], manager.terminal[index+1:]...)
				break
			}
		}
		break
	}
}
