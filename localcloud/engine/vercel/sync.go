package vercel

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type DeploymentCreationError struct{ Err error }

func (e *DeploymentCreationError) Error() string {
	if e == nil || e.Err == nil {
		return "deployment creation outcome needs checking"
	}
	return "deployment creation outcome needs checking: " + e.Err.Error()
}
func (e *DeploymentCreationError) Unwrap() error { return e.Err }

type ProjectCreationError struct{ Err error }

func (e *ProjectCreationError) Error() string {
	if e == nil || e.Err == nil {
		return "project creation outcome needs checking"
	}
	return "project creation outcome needs checking: " + e.Err.Error()
}
func (e *ProjectCreationError) Unwrap() error { return e.Err }

type SyncOptions struct {
	BeforeWrite func() error
	Token       string
	ProjectID   string
	TeamID      string
	EnvKey      string
	BackendURL  string
	Target      string // preview (default) or production
	GitBranch   string // required for preview; production uses the linked production branch
}

type SyncResult struct {
	EnvUpdated    bool   `json:"envUpdated"`
	DeploymentID  string `json:"deploymentID"`
	DeploymentURL string `json:"deploymentURL"`
	Status        string `json:"status"`
}

// GitSource cannot contain a historical SHA. Vercel resolves the selected branch
// against the selected project's repository.
// Provider variants strictly separate fields according to official Vercel API schemas:
// GitHub uses repoId, GitLab uses projectId, Bitbucket uses repoUuid or owner/slug.
type GitSource struct {
	Type          string `json:"type"`
	RepoID        string `json:"repoId,omitempty"`
	ProjectID     string `json:"projectId,omitempty"`
	RepoUUID      string `json:"repoUuid,omitempty"`
	WorkspaceUUID string `json:"workspaceUuid,omitempty"`
	Owner         string `json:"owner,omitempty"`
	Slug          string `json:"slug,omitempty"`
	Ref           string `json:"ref"`
}

func (s GitSource) Summary() string {
	switch s.Type {
	case "github":
		return fmt.Sprintf("github:%s@%s", s.RepoID, s.Ref)
	case "gitlab":
		return fmt.Sprintf("gitlab:%s@%s", s.ProjectID, s.Ref)
	case "bitbucket":
		if s.RepoUUID != "" {
			return fmt.Sprintf("bitbucket:%s@%s", s.RepoUUID, s.Ref)
		}
		return fmt.Sprintf("bitbucket:%s/%s@%s", s.Owner, s.Slug, s.Ref)
	default:
		return fmt.Sprintf("%s@%s", s.Type, s.Ref)
	}
}

var defaultClient = NewVercelClient("", nil)
var environmentKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// SyncFrontend verifies the endpoint and repository before any environment
// mutation, then verifies the exact environment scope before creating a build.
func SyncFrontend(ctx context.Context, client *VercelClient, opts SyncOptions) (*SyncResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		client = defaultClient
	}
	opts.BackendURL = strings.TrimSpace(opts.BackendURL)
	opts.EnvKey = strings.TrimSpace(opts.EnvKey)
	opts.GitBranch = strings.TrimSpace(opts.GitBranch)
	if strings.TrimSpace(opts.Token) == "" || strings.TrimSpace(opts.ProjectID) == "" {
		return nil, fmt.Errorf("Vercel connection and project are required")
	}
	if !environmentKey.MatchString(opts.EnvKey) || len(opts.EnvKey) > 256 {
		return nil, fmt.Errorf("environment key must be a valid variable name")
	}
	if opts.Target == "" {
		opts.Target = "preview"
	}
	if opts.Target != "preview" && opts.Target != "production" {
		return nil, fmt.Errorf("invalid sync target %q (must be preview or production)", opts.Target)
	}
	if opts.Target == "preview" && !validGitRef(opts.GitBranch) {
		return nil, fmt.Errorf("select an explicit valid Git branch for the preview deployment")
	}
	if opts.Target == "production" && opts.GitBranch != "" {
		return nil, fmt.Errorf("production sync uses the linked production branch; clear the preview branch")
	}
	if err := client.validatePublicBackendURL(ctx, opts.BackendURL); err != nil {
		return nil, err
	}
	project, err := client.GetProject(ctx, opts.Token, opts.ProjectID, opts.TeamID)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve Git-linked project: %w", err)
	}
	if project.ID == "" || project.Name == "" {
		return nil, fmt.Errorf("provider returned incomplete project identity")
	}
	source, err := GitSourceFromLink(project.Link, opts.GitBranch)
	if err != nil {
		return nil, err
	}
	envs, err := client.ListEnvVars(ctx, opts.Token, opts.ProjectID, opts.TeamID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environment variables (cannot proceed safely): %w", err)
	}
	matching, err := matchingEnvironment(envs, opts)
	if err != nil {
		return nil, err
	}
	if !matching {
		if opts.BeforeWrite != nil {
			if err := opts.BeforeWrite(); err != nil {
				return nil, err
			}
		}
		if err := client.UpsertScopedEnvVar(ctx, opts.Token, opts.ProjectID, opts.TeamID, opts.EnvKey, opts.BackendURL, []string{opts.Target}, opts.GitBranch); err != nil {
			return nil, fmt.Errorf("failed to update environment variable %s: %w", opts.EnvKey, err)
		}
		verified, err := client.ListEnvVars(ctx, opts.Token, opts.ProjectID, opts.TeamID)
		if err != nil {
			return nil, fmt.Errorf("environment was written but could not be verified; deployment was not created: %w", err)
		}
		ok, err := matchingEnvironment(verified, opts)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("environment was written but its exact target and branch value could not be verified; deployment was not created")
		}
	}
	if opts.BeforeWrite != nil {
		if err := opts.BeforeWrite(); err != nil {
			return nil, err
		}
	}
	dep, err := client.CreateGitDeployment(ctx, opts.Token, project.ID, opts.TeamID, project.Name, opts.Target, source)
	if err != nil {
		return nil, &DeploymentCreationError{Err: err}
	}
	status := dep.ReadyState
	if status == "" {
		status = "QUEUED"
	}
	return &SyncResult{EnvUpdated: !matching, DeploymentID: dep.DeploymentID(), DeploymentURL: dep.URL, Status: status}, nil
}

func matchingEnvironment(envs []VercelEnvVar, opts SyncOptions) (bool, error) {
	count, matching := 0, false
	for _, e := range envs {
		if e.Key != opts.EnvKey || e.GitBranch != opts.GitBranch {
			continue
		}
		for _, target := range e.Target {
			if target != opts.Target {
				continue
			}
			// Upsert can update the entire existing record, including other targets.
			if len(e.Target) != 1 || len(e.CustomEnvironmentIDs) != 0 {
				return false, fmt.Errorf("environment variable %s is shared across targets; create a separate %s entry before syncing", opts.EnvKey, opts.Target)
			}
			count++
			matching = e.Value == opts.BackendURL
		}
	}
	if count > 1 {
		return false, fmt.Errorf("multiple environment variables match the selected scope; resolve duplicates before syncing")
	}
	return matching, nil
}

func validGitRef(ref string) bool {
	if ref == "" || len(ref) > 255 || strings.HasPrefix(ref, "-") || strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".") || strings.Contains(ref, "..") || strings.Contains(ref, "@{") || ref == "@" {
		return false
	}
	for _, r := range ref {
		if r <= ' ' || r == 127 || strings.ContainsRune("~^:?*[\\", r) {
			return false
		}
	}
	for _, part := range strings.Split(ref, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func GitSourceFromLink(link *VercelProjectLink, branch string) (GitSource, error) {
	if link == nil {
		return GitSource{}, fmt.Errorf("selected Vercel project has no Git link; connect it to Git before synchronization")
	}
	if branch == "" {
		branch = link.ProductionBranch
	}
	if !validGitRef(branch) {
		return GitSource{}, fmt.Errorf("selected Vercel Git link is missing a valid branch: %q", branch)
	}

	switch link.Type {
	case "github":
		var id string
		if err := json.Unmarshal(link.RepoID, &id); err != nil {
			var number json.Number
			if err := json.Unmarshal(link.RepoID, &number); err == nil {
				id = number.String()
			}
		}
		if n, err := strconv.ParseUint(id, 10, 64); err != nil || n == 0 {
			return GitSource{}, fmt.Errorf("selected Vercel Git link is missing a valid repository ID")
		}
		return GitSource{Type: "github", RepoID: id, Ref: branch}, nil

	case "gitlab":
		var id string
		if err := json.Unmarshal(link.ProjectID, &id); err != nil {
			var number json.Number
			if err := json.Unmarshal(link.ProjectID, &number); err == nil {
				id = number.String()
			}
		}
		if n, err := strconv.ParseUint(id, 10, 64); err != nil || n == 0 {
			return GitSource{}, fmt.Errorf("selected Vercel Git link is missing a valid GitLab project ID")
		}
		return GitSource{Type: "gitlab", ProjectID: id, Ref: branch}, nil

	case "bitbucket":
		uuid := strings.TrimSpace(link.UUID)
		owner := strings.TrimSpace(link.Owner)
		slug := strings.TrimSpace(link.Slug)
		if uuid == "" && (owner == "" || slug == "") {
			return GitSource{}, fmt.Errorf("selected Vercel Git link is missing valid Bitbucket repository identifiers")
		}
		return GitSource{
			Type:          "bitbucket",
			RepoUUID:      uuid,
			WorkspaceUUID: strings.TrimSpace(link.WorkspaceUUID),
			Owner:         owner,
			Slug:          slug,
			Ref:           branch,
		}, nil

	default:
		return GitSource{}, fmt.Errorf("Git delivery supports github, gitlab, and bitbucket links; unsupported provider %q", link.Type)
	}
}

// SyncVercelEnv cannot safely infer the branch for its old branchless API.
func SyncVercelEnv(ctx context.Context, token, projectID, teamID, envKey, value string) error {
	return fmt.Errorf("select a preview branch and use SyncFrontend")
}
