package vercel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	ErrPreparationStale    = errors.New("preparation_stale: project configuration, environment, or provider link has changed; create a new preparation")
	ErrPreparationExpired  = errors.New("preparation_expired: deployment preparation has expired (5-minute limit); create a new preparation")
	ErrPreparationNotFound = errors.New("preparation_not_found: no active deployment preparation found for this application")
)

type EnvChangeAction string

const (
	EnvChangeCreate EnvChangeAction = "create"
	EnvChangeUpdate EnvChangeAction = "update"
	EnvChangeMatch  EnvChangeAction = "match"
)

type EnvChangeSummary struct {
	Key                  string          `json:"key"`
	Target               string          `json:"target"`
	GitBranch            string          `json:"gitBranch,omitempty"`
	Action               EnvChangeAction `json:"action"`
	CustomEnvironmentIDs []string        `json:"customEnvironmentIds,omitempty"`
}

type DeploymentPreparation struct {
	PreparationID       string             `json:"preparationID"`
	ProjectID           string             `json:"projectID"`
	ProjectRevision     int64              `json:"projectRevision"`
	DeliveryMode        string             `json:"deliveryMode"`
	ProviderProjectID   string             `json:"providerProjectId"`
	ProviderProjectName string             `json:"providerProjectName"`
	ProviderTeamID      string             `json:"providerTeamId"`
	Target              string             `json:"target"`
	Branch              string             `json:"branch,omitempty"`
	GitSourceSummary    string             `json:"gitSourceSummary,omitempty"`
	PublicEndpoint      string             `json:"publicEndpoint"`
	EnvChanges          []EnvChangeSummary `json:"envChanges"`
	Incompatibilities   []string           `json:"incompatibilities,omitempty"`
	WillCreateProject   bool               `json:"willCreateProject,omitempty"`
	IntendedProjectName string             `json:"intendedProjectName,omitempty"`
	FileCount           int                `json:"fileCount,omitempty"`
	TotalBytes          int64              `json:"totalBytes,omitempty"`
	ArtifactID          string             `json:"artifactID,omitempty"`
	ExpiresAt           time.Time          `json:"expiresAt"`
}

// TrustedPreparationSnapshot is retained engine-side only and never exposed across IPC.
type TrustedPreparationSnapshot struct {
	Preparation        DeploymentPreparation
	Token              string
	ResolvedSource     GitSource
	InitialEnvs        []VercelEnvVar
	BindingKey         string
	BackendURL         string
	EndpointGeneration int64
	ArtifactID         string
	ForceNew           bool
	SPARouting         bool
}

var (
	prepMu       sync.Mutex
	preparations = make(map[string]*TrustedPreparationSnapshot) // keyed by local projectID
)

func generatePreparationID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("prep-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// StorePreparation stores a single trusted preparation snapshot for an application.
func StorePreparation(projectID string, snapshot *TrustedPreparationSnapshot) {
	prepMu.Lock()
	defer prepMu.Unlock()
	preparations[projectID] = snapshot
}

// InvalidatePreparation invalidates any cached preparation for the application.
func InvalidatePreparation(projectID string) {
	prepMu.Lock()
	defer prepMu.Unlock()
	delete(preparations, projectID)
}

// GetPreparation returns the current active preparation for the application.
func GetPreparation(projectID, preparationID string) (*TrustedPreparationSnapshot, error) {
	prepMu.Lock()
	defer prepMu.Unlock()
	snap, exists := preparations[projectID]
	if !exists || snap == nil {
		return nil, ErrPreparationNotFound
	}
	if snap.Preparation.PreparationID != preparationID {
		return nil, ErrPreparationNotFound
	}
	if time.Now().After(snap.Preparation.ExpiresAt) {
		delete(preparations, projectID)
		return nil, ErrPreparationExpired
	}
	return snap, nil
}

// ConsumePreparation retrieves and removes the preparation so it cannot be reused.
func ConsumePreparation(projectID, preparationID string) (*TrustedPreparationSnapshot, error) {
	prepMu.Lock()
	defer prepMu.Unlock()
	snap, exists := preparations[projectID]
	if !exists || snap == nil {
		return nil, ErrPreparationNotFound
	}
	if snap.Preparation.PreparationID != preparationID {
		return nil, ErrPreparationNotFound
	}
	delete(preparations, projectID)
	if time.Now().After(snap.Preparation.ExpiresAt) {
		return nil, ErrPreparationExpired
	}
	return snap, nil
}

// CalculateEnvChanges determines what environment variable changes will be applied.
func CalculateEnvChanges(envs []VercelEnvVar, key, value, target, branch string) ([]EnvChangeSummary, error) {
	var changes []EnvChangeSummary
	count := 0
	foundMatch := false
	var matchingVar *VercelEnvVar

	for i := range envs {
		e := &envs[i]
		if e.Key != key || e.GitBranch != branch {
			continue
		}
		for _, t := range e.Target {
			if t == target {
				if len(e.Target) != 1 || len(e.CustomEnvironmentIDs) != 0 {
					return nil, fmt.Errorf("environment variable %s is shared across targets; create a separate %s entry before syncing", key, target)
				}
				count++
				matchingVar = e
				if e.Value == value {
					foundMatch = true
				}
			}
		}
	}

	if count > 1 {
		return nil, fmt.Errorf("multiple environment variables match the selected scope; resolve duplicates before syncing")
	}

	if matchingVar != nil {
		action := EnvChangeUpdate
		if foundMatch {
			action = EnvChangeMatch
		}
		changes = append(changes, EnvChangeSummary{
			Key:       key,
			Target:    target,
			GitBranch: branch,
			Action:    action,
		})
	} else {
		changes = append(changes, EnvChangeSummary{
			Key:       key,
			Target:    target,
			GitBranch: branch,
			Action:    EnvChangeCreate,
		})
	}
	return changes, nil
}

type PrepareGitOptions struct {
	Token              string
	LocalProjectID     string
	ProjectRevision    int64
	ProviderProjectID  string
	ProviderTeamID     string
	Target             string // preview or production
	Branch             string // required for preview
	PublicEndpoint     string
	EnvKey             string
	EndpointGeneration int64
	ForceNew           bool
}

// PrepareVercelGitDeployment performs read-only inspection of the Vercel project and
// calculates exact environment change sets without making any mutations.
func PrepareVercelGitDeployment(ctx context.Context, client *VercelClient, opts PrepareGitOptions) (*DeploymentPreparation, *TrustedPreparationSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		client = defaultClient
	}

	opts.PublicEndpoint = strings.TrimSpace(opts.PublicEndpoint)
	opts.EnvKey = strings.TrimSpace(opts.EnvKey)
	opts.Branch = strings.TrimSpace(opts.Branch)
	opts.Token = strings.TrimSpace(opts.Token)
	opts.ProviderProjectID = strings.TrimSpace(opts.ProviderProjectID)

	if opts.Token == "" || opts.ProviderProjectID == "" {
		return nil, nil, fmt.Errorf("Vercel connection token and provider project ID are required")
	}
	if opts.Target == "" {
		opts.Target = "preview"
	}
	if opts.Target != "preview" && opts.Target != "production" {
		return nil, nil, fmt.Errorf("invalid deployment target %q (must be preview or production)", opts.Target)
	}
	if opts.Target == "preview" && !validGitRef(opts.Branch) {
		return nil, nil, fmt.Errorf("select an explicit valid Git branch for preview deployment")
	}
	if opts.Target == "production" && opts.Branch != "" {
		return nil, nil, fmt.Errorf("production deployment uses the linked production branch; clear preview branch")
	}
	if opts.EnvKey == "" || !environmentKey.MatchString(opts.EnvKey) || len(opts.EnvKey) > 256 {
		return nil, nil, fmt.Errorf("environment key %q must be a valid variable name", opts.EnvKey)
	}

	// 1. Verify endpoint is a valid public address before contacting provider
	if err := client.validatePublicBackendURL(ctx, opts.PublicEndpoint); err != nil {
		return nil, nil, err
	}

	// 2. Read-only provider call: GetProject
	project, err := client.GetProject(ctx, opts.Token, opts.ProviderProjectID, opts.ProviderTeamID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read Vercel project: %w", err)
	}
	if project.ID == "" || project.Name == "" {
		return nil, nil, fmt.Errorf("provider returned incomplete project identity")
	}

	// 3. Resolve Git source from project link
	source, err := GitSourceFromLink(project.Link, opts.Branch)
	if err != nil {
		return nil, nil, err
	}

	// 4. Read-only provider call: ListEnvVars
	envs, err := client.ListEnvVars(ctx, opts.Token, opts.ProviderProjectID, opts.ProviderTeamID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list environment variables: %w", err)
	}

	// 5. Calculate exact env changes
	effectiveBranch := opts.Branch
	if opts.Target == "production" && project.Link != nil {
		effectiveBranch = project.Link.ProductionBranch
	}
	envChanges, err := CalculateEnvChanges(envs, opts.EnvKey, opts.PublicEndpoint, opts.Target, effectiveBranch)
	if err != nil {
		return nil, nil, err
	}

	prepID := generatePreparationID()
	expiresAt := time.Now().Add(5 * time.Minute)

	preparation := DeploymentPreparation{
		PreparationID:       prepID,
		ProjectID:           opts.LocalProjectID,
		ProjectRevision:     opts.ProjectRevision,
		DeliveryMode:        "git",
		ProviderProjectID:   project.ID,
		ProviderProjectName: project.Name,
		ProviderTeamID:      opts.ProviderTeamID,
		Target:              opts.Target,
		Branch:              effectiveBranch,
		GitSourceSummary:    source.Summary(),
		PublicEndpoint:      opts.PublicEndpoint,
		EnvChanges:          envChanges,
		ExpiresAt:           expiresAt,
	}

	snapshot := &TrustedPreparationSnapshot{
		Preparation:        preparation,
		Token:              opts.Token,
		ResolvedSource:     source,
		InitialEnvs:        envs,
		BindingKey:         opts.EnvKey,
		BackendURL:         opts.PublicEndpoint,
		EndpointGeneration: opts.EndpointGeneration,
		ForceNew:           opts.ForceNew,
	}

	StorePreparation(opts.LocalProjectID, snapshot)
	return &preparation, snapshot, nil
}

type PrepareStaticOptions struct {
	Token               string
	LocalProjectID      string
	ProjectRevision     int64
	ProviderProjectID   string // empty if new project
	ProviderProjectName string // required if new project, or for validation
	ProviderTeamID      string
	Target              string // preview or production
	ArtifactID          string
	ArtifactFileCount   int
	ArtifactTotalBytes  int64
	PublicEndpoint      string
	EndpointGeneration  int64
	SPARouting          bool
	ForceNew            bool
}

// PrepareVercelStaticDeployment performs read-only inspection of the Vercel project (or validates local new-project settings)
// and prepares direct static delivery for an owned static artifact.
func PrepareVercelStaticDeployment(ctx context.Context, client *VercelClient, opts PrepareStaticOptions) (*DeploymentPreparation, *TrustedPreparationSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		client = defaultClient
	}

	opts.PublicEndpoint = strings.TrimSpace(opts.PublicEndpoint)
	opts.Token = strings.TrimSpace(opts.Token)
	opts.ProviderProjectID = strings.TrimSpace(opts.ProviderProjectID)
	opts.ProviderProjectName = strings.TrimSpace(opts.ProviderProjectName)
	opts.ArtifactID = strings.TrimSpace(opts.ArtifactID)

	if opts.Token == "" {
		return nil, nil, fmt.Errorf("Vercel connection token is required")
	}
	if opts.ArtifactID == "" {
		return nil, nil, fmt.Errorf("static artifact ID is required")
	}
	if opts.ArtifactFileCount <= 0 || opts.ArtifactFileCount > maxStaticFiles {
		return nil, nil, fmt.Errorf("static deployment must contain between 1 and %d files", maxStaticFiles)
	}
	if opts.ArtifactTotalBytes <= 0 || opts.ArtifactTotalBytes > maxStaticBytes {
		return nil, nil, fmt.Errorf("static deployment exceeds %d bytes limit", maxStaticBytes)
	}
	if opts.Target == "" {
		opts.Target = "preview"
	}
	if opts.Target != "preview" && opts.Target != "production" {
		return nil, nil, fmt.Errorf("invalid deployment target %q (must be preview or production)", opts.Target)
	}

	// 1. Verify endpoint is a valid public address before contacting provider
	if err := client.validatePublicBackendURL(ctx, opts.PublicEndpoint); err != nil {
		return nil, nil, err
	}

	var projectName string
	willCreate := false

	if opts.ProviderProjectID != "" {
		// Existing project: inspect compatibility
		project, err := client.GetProject(ctx, opts.Token, opts.ProviderProjectID, opts.ProviderTeamID)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to read Vercel project: %w", err)
		}
		if project.ID == "" || project.Name == "" {
			return nil, nil, fmt.Errorf("provider returned incomplete project identity")
		}
		if project.Link != nil {
			return nil, nil, fmt.Errorf("direct static delivery requires an unlinked static project; selected project is linked to %s; use Git delivery instead", project.Link.Type)
		}
		if project.Framework != "" || project.BuildCommand != "" || project.InstallCommand != "" || project.RootDirectory != "" || project.OutputDirectory != "" {
			return nil, nil, fmt.Errorf("direct static delivery requires an unlinked static project without framework, build, install, root, or output overrides; use Git delivery for this project")
		}
		projectName = project.Name
	} else {
		// New project creation flow: validate name locally, NEVER call remote API during preparation
		if err := ValidateProjectName(opts.ProviderProjectName); err != nil {
			return nil, nil, fmt.Errorf("invalid project name: %w", err)
		}
		projectName = opts.ProviderProjectName
		willCreate = true
	}

	prepID := generatePreparationID()
	expiresAt := time.Now().Add(5 * time.Minute)

	preparation := DeploymentPreparation{
		PreparationID:       prepID,
		ProjectID:           opts.LocalProjectID,
		ProjectRevision:     opts.ProjectRevision,
		DeliveryMode:        "static",
		ProviderProjectID:   opts.ProviderProjectID,
		ProviderProjectName: projectName,
		ProviderTeamID:      opts.ProviderTeamID,
		Target:              opts.Target,
		PublicEndpoint:      opts.PublicEndpoint,
		EnvChanges:          []EnvChangeSummary{}, // Static bundle built locally, no provider env mutation needed
		WillCreateProject:   willCreate,
		IntendedProjectName: opts.ProviderProjectName,
		FileCount:           opts.ArtifactFileCount,
		TotalBytes:          opts.ArtifactTotalBytes,
		ArtifactID:          opts.ArtifactID,
		ExpiresAt:           expiresAt,
	}

	snapshot := &TrustedPreparationSnapshot{
		Preparation:        preparation,
		Token:              opts.Token,
		BackendURL:         opts.PublicEndpoint,
		EndpointGeneration: opts.EndpointGeneration,
		ArtifactID:         opts.ArtifactID,
		ForceNew:           opts.ForceNew,
		SPARouting:         opts.SPARouting,
	}

	StorePreparation(opts.LocalProjectID, snapshot)
	return &preparation, snapshot, nil
}
