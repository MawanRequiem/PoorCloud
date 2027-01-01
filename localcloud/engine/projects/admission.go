package projects

import (
	"context"
	"fmt"
	"sync"

	"localcloud/engine/core"
)

// checkHostAllocation checks saved limits, substituting the candidate when present.
// Saves only enforce strict mode. Launch warnings need explicit manual consent.
func checkHostAllocation(id string, candidate *ProjectConfig, confirm func(string) bool) error {
	return evaluateHostAllocation(id, candidate, candidate == nil, confirm)
}

func evaluateHostAllocation(id string, candidate *ProjectConfig, launching bool, confirm func(string) bool) error {
	settings, err := core.LoadConfig()
	if err != nil {
		return err
	}
	var policy core.HostProtection
	if settings.HostProtection != nil {
		policy = *settings.HostProtection
	}
	if err := policy.Validate(); err != nil {
		return err
	}
	if policy.Mode == "unrestricted" || !launching && policy.Mode != "strict" {
		return nil
	}
	var total core.Allocation
	add := func(cfg *ProjectConfig) {
		if len(cfg.Services) == 0 {
			total.CPU += cfg.Run.CPUCores
			total.MemoryMB += cfg.Run.MemoryMB
			return
		}
		for _, service := range cfg.Services {
			total.CPU += service.CPUCores
			total.MemoryMB += service.MemoryMB
		}
	}
	registry.mu.RLock()
	for projectID, project := range registry.projects {
		if candidate == nil || projectID != id {
			add(&project.Config)
		}
	}
	registry.mu.RUnlock()
	if candidate != nil {
		add(candidate)
	}
	err = policy.CheckAllocation(core.GetSystemInfo(), total, false)
	if err == nil || policy.Mode == "strict" {
		return err
	}
	warning := fmt.Errorf("host allocation warning: %w", err)
	if confirm == nil || !confirm(warning.Error()) {
		return warning
	}
	// Recheck after the dialog. Never accept newly changed allocation warnings
	// or a policy switched to strict while the dialog was open.
	if current := evaluateHostAllocation(id, candidate, launching, nil); current != nil && current.Error() != warning.Error() {
		return current
	}
	return nil
}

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
func acquireStopAdmission(projectID string, borrowed <-chan struct{}) (*ProjectAdmissionToken, bool) {
	for {
		if token, err := AcquireProjectAdmission(projectID, "application stop"); err == nil {
			return token, true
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
			select {
			case <-released:
			case <-borrowed:
				return nil, false
			}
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
