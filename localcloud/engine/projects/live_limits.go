package projects

import (
	"errors"
	"fmt"
	"math"

	"localcloud/engine/process"
)

type LiveLimitRequest struct {
	ProjectID        string  `json:"projectID"`
	ServiceID        string  `json:"serviceID"`
	ApplicationRunID string  `json:"applicationRunID"`
	ServiceRunID     string  `json:"serviceRunID"`
	ConfigRevision   int64   `json:"configRevision"`
	CPUCores         float64 `json:"cpuCores"`
	MemoryMB         int64   `json:"memoryMB"`
}

type LiveLimitImpact struct {
	CurrentCPUCores float64 `json:"currentCPUCores"`
	CurrentMemoryMB int64   `json:"currentMemoryMB"`
	CPU             string  `json:"cpu"`
	Memory          string  `json:"memory"`
}

func PrepareLiveLimits(request LiveLimitRequest) (LiveLimitImpact, error) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	_, _, impact, err := liveLimitOwnerLocked(request)
	return impact, err
}

func liveLimitOwnerLocked(request LiveLimitRequest) (*Project, *managedService, LiveLimitImpact, error) {
	p := registry.projects[request.ProjectID]
	if p == nil || request.ConfigRevision == 0 || p.ConfigRevision != request.ConfigRevision {
		return nil, nil, LiveLimitImpact{}, fmt.Errorf("settings changed; reload before editing limits")
	}
	run := p.serviceRuns[request.ServiceID]
	if run == nil || run.runID != request.ServiceRunID || p.RunID != request.ApplicationRunID || run.status != "running" || run.stopping {
		return nil, nil, LiveLimitImpact{}, fmt.Errorf("service run changed; reload before editing limits")
	}
	if request.CPUCores <= 0 || request.CPUCores > 128 || math.IsNaN(request.CPUCores) || request.MemoryMB <= 0 || request.MemoryMB > 1048576 {
		return nil, nil, LiveLimitImpact{}, fmt.Errorf("invalid requested CPU or memory limit")
	}
	current := run.config
	for _, service := range p.Config.Services {
		if service.ServiceID == request.ServiceID {
			current = service
			break
		}
	}
	impact := LiveLimitImpact{CurrentCPUCores: current.CPUCores, CurrentMemoryMB: current.MemoryMB, CPU: "unchanged", Memory: "unchanged"}
	if request.CPUCores != impact.CurrentCPUCores {
		impact.CPU = "restart"
		if run.limitsStatus == "unknown" {
			impact.CPU = "blocked"
		} else if run.running != nil && run.running.SupportsLiveCPUCap(request.CPUCores) {
			impact.CPU = "live"
		}
	}
	if request.MemoryMB != impact.CurrentMemoryMB {
		impact.Memory = "restart"
	}
	return p, run, impact, nil
}

// ApplyLiveLimits only applies changes supported by the current owner. A caller
// must separately request any restart; this operation never stops a service.
func ApplyLiveLimits(request LiveLimitRequest) error {
	token, err := AcquireProjectAdmission(request.ProjectID, "live limits")
	if err != nil {
		return err
	}
	defer token.Release()
	registry.persistMu.Lock()
	defer registry.persistMu.Unlock()
	registry.mu.RLock()
	p, run, impact, err := liveLimitOwnerLocked(request)
	if err != nil {
		registry.mu.RUnlock()
		return err
	}
	if impact.CPU != "live" || impact.Memory != "unchanged" {
		registry.mu.RUnlock()
		return fmt.Errorf("requested limits cannot be applied live")
	}
	candidate := cloneProject(p)
	registry.mu.RUnlock()
	var service *ServiceConfig
	for i := range candidate.Config.Services {
		if candidate.Config.Services[i].ServiceID == request.ServiceID {
			service = &candidate.Config.Services[i]
			break
		}
	}
	if service == nil {
		return fmt.Errorf("configured service no longer matches the running owner")
	}
	service.CPUCores = request.CPUCores
	if primaryServiceID(&candidate) == request.ServiceID {
		candidate.Config.Run.CPUCores = request.CPUCores
		candidate.RunConfig.CPUCores = request.CPUCores
	}
	candidate.ConfigRevision++
	if err := checkHostAllocation(request.ProjectID, &candidate.Config, nil); err != nil {
		return err
	}
	markUnknown := func() {
		registry.mu.Lock()
		defer registry.mu.Unlock()
		if ownsServiceLocked(registry.projects[request.ProjectID], request.ApplicationRunID, run) {
			run.limitsStatus, p.LimitsStatus = "unknown", "unknown"
			p.Revision++
		}
	}
	if err := run.running.SetLiveCPUCap(request.CPUCores); err != nil {
		if errors.Is(err, process.ErrLimitStateUnknown) {
			markUnknown()
		}
		return err
	}
	if err := registry.persistCandidate(request.ProjectID, &candidate); err != nil {
		if rollback := run.running.SetLiveCPUCap(impact.CurrentCPUCores); rollback != nil {
			markUnknown()
			return errors.Join(err, fmt.Errorf("restore previous CPU cap: %w", rollback))
		}
		return err
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	p.Config, p.RunConfig, p.ConfigRevision = candidate.Config, candidate.RunConfig, candidate.ConfigRevision
	p.Revision++
	return nil
}
