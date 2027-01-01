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
		if run.limitsStatus == "unknown" {
			impact.Memory = "blocked"
		} else if run.running != nil && run.running.SupportsLiveMemoryCap() {
			impact.Memory = "live"
		}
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
	if (impact.CPU != "live" && impact.CPU != "unchanged") || (impact.Memory != "live" && impact.Memory != "unchanged") || impact.CPU == "unchanged" && impact.Memory == "unchanged" {
		registry.mu.RUnlock()
		return fmt.Errorf("requested limits cannot be applied live")
	}
	candidate := cloneProject(p)
	registry.mu.RUnlock()
	if _, err := setLimitCandidate(&candidate, request); err != nil {
		return err
	}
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
	cpuChanged, memoryChanged := false, false
	rollback := func(cause error) error {
		var restore error
		if memoryChanged {
			restore = run.running.SetLiveMemoryCap(impact.CurrentMemoryMB)
		}
		if cpuChanged {
			restore = errors.Join(restore, run.running.SetLiveCPUCap(impact.CurrentCPUCores))
		}
		if restore != nil || errors.Is(cause, process.ErrLimitStateUnknown) {
			markUnknown()
			return errors.Join(cause, restore)
		}
		return cause
	}
	if impact.CPU == "live" {
		if err := run.running.SetLiveCPUCap(request.CPUCores); err != nil {
			return rollback(err)
		}
		cpuChanged = true
	}
	if impact.Memory == "live" {
		if err := run.running.SetLiveMemoryCap(request.MemoryMB); err != nil {
			return rollback(err)
		}
		memoryChanged = true
	}
	if err := registry.persistCandidate(request.ProjectID, &candidate); err != nil {
		return rollback(err)
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	p.Config, p.RunConfig, p.ConfigRevision = candidate.Config, candidate.RunConfig, candidate.ConfigRevision
	p.Revision++
	return nil
}

func setLimitCandidate(candidate *Project, request LiveLimitRequest) (*ServiceConfig, error) {
	for i := range candidate.Config.Services {
		service := &candidate.Config.Services[i]
		if service.ServiceID != request.ServiceID {
			continue
		}
		service.CPUCores, service.MemoryMB = request.CPUCores, request.MemoryMB
		if primaryServiceID(candidate) == request.ServiceID {
			candidate.Config.Run.CPUCores, candidate.Config.Run.MemoryMB = request.CPUCores, request.MemoryMB
			candidate.RunConfig.CPUCores, candidate.RunConfig.MemoryMB = request.CPUCores, request.MemoryMB
		}
		candidate.ConfigRevision++
		return service, nil
	}
	return nil, fmt.Errorf("configured service no longer matches the running owner")
}

// RestartWithLimits starts only the selected command with prospective limits.
// It persists them after readiness; failures restore the old service settings.
func RestartWithLimits(request LiveLimitRequest, cb ApplicationCallbacks) error {
	id, serviceID := request.ProjectID, request.ServiceID
	token, err := AcquireProjectAdmission(id, "restart with limits")
	if err != nil {
		return err
	}
	defer token.Release()
	registry.mu.RLock()
	p, run, impact, err := liveLimitOwnerLocked(request)
	if err != nil {
		registry.mu.RUnlock()
		return err
	}
	if run.running == nil || run.runtimeMode != "" || impact.CPU == "unchanged" && impact.Memory == "unchanged" {
		registry.mu.RUnlock()
		return fmt.Errorf("no supported service limit change to restart")
	}
	candidate := cloneProject(p)
	registry.mu.RUnlock()
	replacement, err := setLimitCandidate(&candidate, request)
	if err != nil {
		return err
	}
	if err := evaluateHostAllocation(id, &candidate.Config, true, cb.ConfirmHostWarning); err != nil {
		return err
	}
	if err := stopServiceAdmitted(id, serviceID); err != nil {
		return err
	}
	start := func(config *ServiceConfig) error {
		return startServiceAdmitted(id, serviceID, request.ConfigRevision, cb, nil, config)
	}
	err = start(replacement)
	if err == nil {
		registry.mu.RLock()
		started := p.serviceRuns[serviceID]
		if started == nil || started.status != "running" || started.limitsStatus != "enforced" {
			err = fmt.Errorf("restarted service did not report enforced limits")
		}
		registry.mu.RUnlock()
	}
	if err == nil {
		err = changeProject(id, func(current *Project) error {
			if err := checkHostAllocation(id, &candidate.Config, nil); err != nil {
				return err
			}
			_, err := setLimitCandidate(current, request)
			return err
		})
		if err == nil {
			return nil
		}
	}
	if stopErr := stopServiceAdmitted(id, serviceID); stopErr != nil {
		return errors.Join(err, fmt.Errorf("stop service before restoring previous limits: %w", stopErr))
	}
	if restoreErr := start(nil); restoreErr != nil {
		return errors.Join(err, fmt.Errorf("restart service with previous limits: %w", restoreErr))
	}
	return err
}
