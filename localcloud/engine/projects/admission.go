package projects

import (
	"context"
	"fmt"
	"sync"
)

type projectAdmission struct {
	mu       sync.Mutex
	held     bool
	owner    string
	released chan struct{}
}

type ProjectAdmissionToken struct {
	releaseOnce sync.Once
	release     func()
}

func (token *ProjectAdmissionToken) Release() {
	if token == nil {
		return
	}
	token.releaseOnce.Do(token.release)
}

var projectAdmissions sync.Map

func AcquireProjectAdmission(projectID, owner string) (*ProjectAdmissionToken, error) {
	if projectID == "" {
		return nil, fmt.Errorf("project ID is required")
	}
	value, _ := projectAdmissions.LoadOrStore(projectID, &projectAdmission{})
	admission := value.(*projectAdmission)
	admission.mu.Lock()
	defer admission.mu.Unlock()
	if admission.held {
		return nil, fmt.Errorf("project %s already has an active %s operation", projectID, admission.owner)
	}
	admission.held = true
	admission.owner = owner
	admission.released = make(chan struct{})
	return &ProjectAdmissionToken{release: func() {
		admission.mu.Lock()
		admission.held = false
		admission.owner = ""
		close(admission.released)
		admission.mu.Unlock()
	}}, nil
}

// Stop first cancels the current startup/publication owner, then waits for its
// admission to drain. Returning a conflict here would strand stopDone forever.
func acquireStopAdmission(projectID string) *ProjectAdmissionToken {
	for {
		if token, err := AcquireProjectAdmission(projectID, "application stop"); err == nil {
			return token
		}
		value, ok := projectAdmissions.Load(projectID)
		if !ok {
			continue
		}
		admission := value.(*projectAdmission)
		admission.mu.Lock()
		held, released := admission.held, admission.released
		admission.mu.Unlock()
		if held {
			<-released
		}
	}
}

func resetProjectAdmissions() {
	projectAdmissions.Range(func(key, _ any) bool {
		projectAdmissions.Delete(key)
		return true
	})
}

// WaitForProjectIdle waits for the current owner only, without holding registry locks.
func WaitForProjectIdle(ctx context.Context, id string) bool {
	if value, ok := projectAdmissions.Load(id); ok {
		a := value.(*projectAdmission)
		a.mu.Lock()
		released := a.released
		a.mu.Unlock()
		if released != nil {
			select {
			case <-released:
			case <-ctx.Done():
				return false
			}
		}
	}
	return ctx.Err() == nil
}
