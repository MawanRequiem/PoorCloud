package projects

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/google/uuid"
	"localcloud/engine/core"
)

// FrontendDeployment records operation identity and recovery information, never tokens.
type FrontendDeployment struct {
	OperationID                string                  `json:"operationID"`
	ConfigRevision             int64                   `json:"configRevision"`
	Phase                      string                  `json:"phase,omitempty"`
	Target                     PublicationTarget       `json:"target,omitempty"`
	TeamID                     string                  `json:"teamID,omitempty"`
	ProjectID                  string                  `json:"projectID,omitempty"`
	SourceIdentity             string                  `json:"sourceIdentity,omitempty"`
	EndpointSnapshot           string                  `json:"endpointSnapshot,omitempty"`
	EndpointGeneration         int64                   `json:"endpointGeneration,omitempty"`
	PublicationGeneration      int64                   `json:"publicationGeneration,omitempty"`
	OriginRegistrationApproved bool                    `json:"originRegistrationApproved"`
	DeploymentOrigin           string                  `json:"deploymentOrigin,omitempty"`
	PreviousSuccessfulOrigin   *DeploymentOriginRecord `json:"previousSuccessfulOrigin,omitempty"`
	ArtifactID                 string                  `json:"artifactID,omitempty"`
	DeploymentID               string                  `json:"deploymentID"`
	URL                        string                  `json:"url"`
	Status                     string                  `json:"status"`
	Error                      string                  `json:"error,omitempty"`
	CreatedAt                  string                  `json:"createdAt,omitempty"`
	PriorUnresolvedOpID        string                  `json:"priorUnresolvedOpId,omitempty"`
}

func cloneDeployment(d *FrontendDeployment) *FrontendDeployment {
	if d == nil {
		return nil
	}
	c := *d
	if d.PreviousSuccessfulOrigin != nil {
		previous := *d.PreviousSuccessfulOrigin
		c.PreviousSuccessfulOrigin = &previous
	}
	return &c
}

func cloneBuildRecord(record *ServiceBuildRecord) *ServiceBuildRecord {
	if record == nil {
		return nil
	}
	clone := *record
	return &clone
}

func cloneProjectConfig(cfg ProjectConfig) ProjectConfig {
	cfg.Services = slices.Clone(cfg.Services)
	for i := range cfg.Services {
		service := &cfg.Services[i]
		service.DevCommand = cloneStructuredCommand(service.DevCommand)
		service.BuildCommand = cloneStructuredCommand(service.BuildCommand)
		service.PreviewCommand = cloneStructuredCommand(service.PreviewCommand)
		service.EnvBindings = maps.Clone(service.EnvBindings)
		service.SecretRefs = maps.Clone(service.SecretRefs)
		service.RuntimeSelection = cloneRuntimeSelection(service.RuntimeSelection)
		service.Recipe = cloneRecipe(service.Recipe)
		service.Docker = cloneDockerService(service.Docker)
	}
	if cfg.Frontend != nil {
		frontend := *cfg.Frontend
		frontend.Bindings = slices.Clone(frontend.Bindings)
		cfg.Frontend = &frontend
	}
	if cfg.BackendEndpoint != nil {
		endpoint := *cfg.BackendEndpoint
		endpoint.AllowedOrigins = slices.Clone(endpoint.AllowedOrigins)
		endpoint.Bindings = slices.Clone(endpoint.Bindings)
		cfg.BackendEndpoint = &endpoint
	}
	if cfg.VercelDelivery != nil {
		delivery := *cfg.VercelDelivery
		cfg.VercelDelivery = &delivery
	}
	cfg.AuthorizedRoots = slices.Clone(cfg.AuthorizedRoots)
	cfg.URLActions = slices.Clone(cfg.URLActions)
	cfg.Environment = maps.Clone(cfg.Environment)
	cfg.DockerLinks = slices.Clone(cfg.DockerLinks)
	return cfg
}

func cloneRuntimeSelection(selection *RuntimeSelectionConfig) *RuntimeSelectionConfig {
	if selection == nil {
		return nil
	}
	clone := *selection
	return &clone
}

func cloneRecipe(recipe *RecipeConfig) *RecipeConfig {
	if recipe == nil {
		return nil
	}
	clone := *recipe
	return &clone
}

func cloneDockerService(docker *DockerServiceConfig) *DockerServiceConfig {
	if docker == nil {
		return nil
	}
	clone := *docker
	clone.AuthorizedComposePaths = slices.Clone(docker.AuthorizedComposePaths)
	clone.WritableMountSubpaths = slices.Clone(docker.WritableMountSubpaths)
	return &clone
}

func cloneStructuredCommand(command *StructuredCommand) *StructuredCommand {
	if command == nil {
		return nil
	}
	clone := *command
	clone.Args = slices.Clone(command.Args)
	return &clone
}

func cloneProject(p *Project) Project {
	c := *p
	runtime := captureEndpointRuntime(p)
	c.endpointSnapshot = &runtime
	c.Config = cloneProjectConfig(p.Config)
	c.Deployment = cloneDeployment(p.Deployment)
	c.Builds = cloneBuildRecords(p.Builds)
	if p.ScanResult != nil {
		scan := *p.ScanResult
		scan.Scripts = maps.Clone(scan.Scripts)
		scan.Dependencies = maps.Clone(scan.Dependencies)
		c.ScanResult = &scan
	}
	if p.LastOOMAt != nil {
		lastOOM := *p.LastOOMAt
		c.LastOOMAt = &lastOOM
	}
	if p.StartedAt != nil {
		started := *p.StartedAt
		c.StartedAt = &started
	}
	return c
}

func cloneBuildRecords(records map[string]ServiceBuildRecord) map[string]ServiceBuildRecord {
	if records == nil {
		return nil
	}
	clone := make(map[string]ServiceBuildRecord, len(records))
	for key, record := range records {
		clone[key] = record
	}
	return clone
}

// changeProject serializes configuration candidates. I/O never holds the state
// mutex and failed writes never expose a candidate or roll back a newer update.
func changeProject(id string, change func(*Project) error) error {
	registry.persistMu.Lock()
	defer registry.persistMu.Unlock()
	registry.mu.RLock()
	p, ok := registry.projects[id]
	if !ok {
		registry.mu.RUnlock()
		return fmt.Errorf("project %s not found", id)
	}
	candidate := cloneProject(p)
	publishing, frontend := p.PublishingStatus, p.FrontendStatus
	registry.mu.RUnlock()
	if err := change(&candidate); err != nil {
		return err
	}
	// Callbacks may assign caller-owned settings or return a deployment pointer.
	// Persist and commit our own values so later caller edits cannot bypass a
	// revision check or change the in-memory state without a successful write.
	candidate.Config = cloneProjectConfig(candidate.Config)
	candidate.Deployment = cloneDeployment(candidate.Deployment)
	if err := registry.persistCandidate(id, &candidate); err != nil {
		return err
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if !reflect.DeepEqual(p.Config.Frontend, candidate.Config.Frontend) {
		revokeFrontendDeploymentOriginsLocked(p)
	}
	p.Config = candidate.Config
	p.RunConfig = candidate.RunConfig
	p.ConfigRevision = candidate.ConfigRevision
	p.Deployment = candidate.Deployment
	p.Builds = candidate.Builds
	// Runtime callbacks can advance independently while the snapshot is saved.
	if candidate.PublishingStatus != publishing && p.PublishingStatus == publishing {
		p.PublishingStatus = candidate.PublishingStatus
	}
	if candidate.FrontendStatus != frontend && p.FrontendStatus == frontend {
		p.FrontendStatus = candidate.FrontendStatus
	}
	p.Revision++
	return nil
}

func BeginFrontendDeployment(id string) (*FrontendDeployment, error) {
	return BeginFrontendDeploymentExplicit(id, false)
}

func BeginFrontendDeploymentExplicit(id string, forceNew bool) (*FrontendDeployment, error) {
	return beginFrontendDeployment(id, forceNew, 0)
}

func BeginFrontendDeploymentAt(id string, revision int64) (*FrontendDeployment, error) {
	return beginFrontendDeployment(id, false, revision)
}

func beginFrontendDeployment(id string, forceNew bool, revision int64) (*FrontendDeployment, error) {
	token, err := AcquireProjectAdmission(id, "deployment prepare")
	if err != nil {
		return nil, err
	}
	defer token.Release()
	var result *FrontendDeployment
	err = changeProject(id, func(p *Project) error {
		if revision != 0 && p.ConfigRevision != revision {
			return fmt.Errorf("settings changed before deployment")
		}
		if p.Config.Frontend == nil {
			return fmt.Errorf("no frontend connection configured")
		}
		var priorUnresolvedOpID string
		if p.Deployment != nil && (p.Deployment.Status == "syncing" || p.Deployment.Status == "unknown") {
			if !forceNew {
				if p.Deployment.DeploymentID == "" {
					return fmt.Errorf("previous deployment request has an unknown outcome; check Vercel before unlinking and retrying")
				}
				result = cloneDeployment(p.Deployment)
				return nil
			}
			priorUnresolvedOpID = p.Deployment.OperationID
		}
		sourceIdentity := "git"
		if p.Config.VercelDelivery != nil {
			sourceIdentity = string(p.Config.VercelDelivery.DeliveryMode)
			if p.Config.VercelDelivery.SourceServiceID != "" {
				sourceIdentity += ":" + p.Config.VercelDelivery.SourceServiceID
			}
		}
		if p.Config.Frontend != nil && p.Config.Frontend.Branch != "" {
			sourceIdentity += ":" + p.Config.Frontend.Branch
		}
		decision, err := resolveProjectEndpoints(p)
		if err != nil {
			return err
		}
		// Beginning a journal is a local, durable reservation. It must not
		// perform the strict public-endpoint/health gate; SyncFrontendDeployment
		// and the newer preparation API perform that check before provider
		// mutation. Keep the intended binding metadata even while its public URL
		// is still unresolved so recovery can display the pending operation.
		binding, _ := decision.serviceBindings(p.Config, true, false)
		endpointSnapshot := encodeBuildEndpoint(binding)
		deployment := &FrontendDeployment{
			OperationID: uuid.NewString(), ConfigRevision: p.ConfigRevision, Phase: "creating",
			Target: p.Config.Publishing.Target, Status: "syncing", SourceIdentity: sourceIdentity,
			EndpointSnapshot: endpointSnapshot, EndpointGeneration: p.EndpointGeneration,
			PublicationGeneration: p.PublicationGeneration, PreviousSuccessfulOrigin: previousSuccessfulDeploymentOrigin(p.Deployment),
			CreatedAt:           time.Now().UTC().Format(time.RFC3339),
			PriorUnresolvedOpID: priorUnresolvedOpID,
		}
		if priorUnresolvedOpID != "" {
			deployment.Error = fmt.Sprintf("previous operation %s has unknown outcome; duplicate deployment may exist", priorUnresolvedOpID)
		}
		if p.Config.Frontend != nil {
			deployment.TeamID = p.Config.Frontend.TeamID
			deployment.ProjectID = p.Config.Frontend.ProjectID
		}
		result = deployment
		p.Deployment = result
		p.FrontendStatus = "syncing"
		return nil
	})
	return result, err
}

func FinishFrontendDeployment(id, operationID, deploymentID, url, status, message string) error {
	token, err := AcquireProjectAdmission(id, "deployment finish")
	if err != nil {
		return err
	}
	defer token.Release()
	var previous *DeploymentOriginRecord
	err = changeProject(id, func(p *Project) error {
		if p.Deployment == nil || p.Deployment.OperationID != operationID || p.Deployment.ConfigRevision != p.ConfigRevision || p.Config.Frontend == nil {
			return fmt.Errorf("deployment operation superseded")
		}
		d := p.Deployment
		if d.PreviousSuccessfulOrigin != nil {
			copy := *d.PreviousSuccessfulOrigin
			previous = &copy
		}
		if deploymentID != "" {
			d.DeploymentID = deploymentID
		}
		if url != "" {
			d.URL = url
		}
		d.Status = status
		d.Error = message
		d.Phase = status
		if status == "deployed" || status == "succeeded" {
			d.PreviousSuccessfulOrigin = nil
		}
		p.FrontendStatus = status
		return nil
	})
	if err != nil {
		return err
	}
	registry.mu.Lock()
	p := registry.projects[id]
	if p == nil || p.Deployment == nil || p.Deployment.OperationID != operationID {
		registry.mu.Unlock()
		return fmt.Errorf("deployment operation superseded")
	}
	err = syncFrontendDeploymentOriginLocked(p, previous)
	registry.mu.Unlock()
	_ = core.RecordActivity("deployments", core.Activity{ProjectID: id, OperationID: operationID, Kind: "vercel", Status: status})
	return err
}
