package vercel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	ErrVercelAuth      = errors.New("vercel: authentication failed — check your API token")
	ErrVercelForbidden = errors.New("vercel: access denied — check project and team permissions")
	ErrVercelNotFound  = errors.New("vercel: project or resource not found")
	ErrVercelRateLimit = errors.New("vercel: rate limited — try again later")
	ErrVercelServer    = errors.New("vercel: server error — Vercel may be experiencing issues")
	ErrVercelDeploy    = errors.New("vercel: deployment trigger failed")
)

type VercelClient struct {
	BaseURL    string
	HTTPClient *http.Client
	lookupIP   func(context.Context, string) ([]net.IPAddr, error)
}

func NewVercelClient(baseURL string, client *http.Client) *VercelClient {
	if baseURL == "" {
		baseURL = "https://api.vercel.com"
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return &VercelClient{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		HTTPClient: client,
		lookupIP:   net.DefaultResolver.LookupIPAddr,
	}
}

type VercelProject struct {
	ID              string             `json:"id"`
	Name            string             `json:"name"`
	Framework       string             `json:"framework,omitempty"`
	Link            *VercelProjectLink `json:"link,omitempty"`
	BuildCommand    string             `json:"buildCommand,omitempty"`
	InstallCommand  string             `json:"installCommand,omitempty"`
	OutputDirectory string             `json:"outputDirectory,omitempty"`
	RootDirectory   string             `json:"rootDirectory,omitempty"`
}

// VercelProjectLink contains provider metadata returned by the selected
// project. It is trusted as repository identity, while the requested ref is
// supplied explicitly by the caller.
type VercelProjectLink struct {
	Type                     string          `json:"type"`
	Repo                     string          `json:"repo,omitempty"`
	RepoID                   json.RawMessage `json:"repoId,omitempty"`
	Org                      string          `json:"org,omitempty"`
	ProductionBranch         string          `json:"productionBranch,omitempty"`
	ProjectID                json.RawMessage `json:"projectId,omitempty"`
	ProjectName              string          `json:"projectName,omitempty"`
	ProjectNamespace         string          `json:"projectNamespace,omitempty"`
	ProjectNameWithNamespace string          `json:"projectNameWithNamespace,omitempty"`
	ProjectURL               string          `json:"projectUrl,omitempty"`
	Name                     string          `json:"name,omitempty"`
	Slug                     string          `json:"slug,omitempty"`
	Owner                    string          `json:"owner,omitempty"`
	UUID                     string          `json:"uuid,omitempty"`
	WorkspaceUUID            string          `json:"workspaceUuid,omitempty"`
}

type VercelPagination struct {
	Count int   `json:"count"`
	Prev  int64 `json:"prev,omitempty"`
	Next  int64 `json:"next,omitempty"`
}

type VercelProjectsResponse struct {
	Projects   []VercelProject  `json:"projects"`
	Pagination VercelPagination `json:"pagination"`
}

type ListDeploymentsResponse struct {
	Deployments []VercelDeployment `json:"deployments"`
	Pagination  VercelPagination   `json:"pagination"`
}

type VercelEnvVar struct {
	ID                   string   `json:"id"`
	Key                  string   `json:"key"`
	Value                string   `json:"value"`
	Target               []string `json:"target"`
	GitBranch            string   `json:"gitBranch,omitempty"`
	CustomEnvironmentIDs []string `json:"customEnvironmentIds,omitempty"`
}

type VercelDeployment struct {
	CreatedAt  int64              `json:"createdAt,omitempty"`
	Created    int64              `json:"created,omitempty"`
	ProjectID  string             `json:"projectId,omitempty"`
	GitSource  *RecoveryGitSource `json:"gitSource,omitempty"`
	ID         string             `json:"id,omitempty"`
	UID        string             `json:"uid"`
	Name       string             `json:"name"`
	URL        string             `json:"url"`
	ReadyState string             `json:"readyState"`
	Target     string             `json:"target,omitempty"`
	Meta       map[string]string  `json:"meta,omitempty"`
}

type RecoveryGitSource struct {
	VercelProjectLink
	Ref      string `json:"ref"`
	RepoUUID string `json:"repoUuid,omitempty"`
}

func (c *VercelClient) recoveryDeployment(ctx context.Context, token, id, team string) (*VercelDeployment, error) {
	endpoint := c.BaseURL + "/v13/deployments/" + url.PathEscape(id) + "?withGitRepoInfo=true"
	if team != "" {
		endpoint += "&teamId=" + url.QueryEscape(team)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if err != nil {
		return nil, err
	}
	if len(body) > 2*1024*1024 {
		return nil, fmt.Errorf("provider response too large")
	}
	if err := checkVercelResponse(resp.StatusCode, body); err != nil {
		return nil, err
	}
	var result VercelDeployment
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (d *VercelDeployment) DeploymentID() string {
	if d == nil {
		return ""
	}
	if d.ID != "" {
		return d.ID
	}
	return d.UID
}

// CreateDeploymentResponse handles both 'id' (create) and 'uid' (legacy/list) fields.
type CreateDeploymentResponse struct {
	ID         string `json:"id"`
	UID        string `json:"uid"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	ReadyState string `json:"readyState"`
	Target     string `json:"target,omitempty"`
}

// DeploymentID returns the authoritative deployment ID, preferring 'id' over 'uid'.
func (r *CreateDeploymentResponse) DeploymentID() string {
	if r == nil {
		return ""
	}
	if r.ID != "" {
		return r.ID
	}
	return r.UID
}

type VercelDeploymentStatus struct {
	ID         string `json:"id"`
	URL        string `json:"url"`
	ReadyState string `json:"readyState"` // "READY", "BUILDING", "INITIALIZING", "ERROR", "CANCELED"
}

func checkVercelResponse(statusCode int, body []byte) error {
	switch statusCode {
	case http.StatusOK, http.StatusCreated:
		var result struct {
			Error  json.RawMessage   `json:"error"`
			Errors []json.RawMessage `json:"errors"`
		}
		if len(body) > 0 && json.Unmarshal(body, &result) == nil && ((len(result.Error) > 0 && string(result.Error) != "null") || len(result.Errors) > 0) {
			return fmt.Errorf("provider rejected the operation")
		}
		return nil
	case http.StatusUnauthorized:
		return ErrVercelAuth
	case http.StatusForbidden:
		return ErrVercelForbidden
	case http.StatusNotFound:
		return ErrVercelNotFound
	case http.StatusTooManyRequests:
		return ErrVercelRateLimit
	default:
		if statusCode >= 500 {
			return ErrVercelServer
		}
		if len(body) > 0 {
			return fmt.Errorf("provider rejected the operation (HTTP %d)", statusCode)
		}
		return fmt.Errorf("unexpected status code: %d", statusCode)
	}
}

func (c *VercelClient) GetProject(ctx context.Context, token, projectID, teamID string) (*VercelProject, error) {
	reqURL := fmt.Sprintf("%s/v9/projects/%s", c.BaseURL, url.PathEscape(projectID))
	if teamID != "" {
		reqURL += fmt.Sprintf("?teamId=%s", url.QueryEscape(teamID))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if readErr != nil {
		return nil, readErr
	}
	if len(body) > 2*1024*1024 {
		return nil, fmt.Errorf("provider response too large")
	}
	if err := checkVercelResponse(resp.StatusCode, body); err != nil {
		return nil, err
	}

	var p VercelProject
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

var projectNameRegex = regexp.MustCompile(`^[a-z0-9][a-z0-9-_]{0,99}$`)

// ValidateProjectName validates a Vercel project name locally according to
// Vercel's naming rules (1-100 lowercase alphanumeric, hyphen, underscore; starts with alphanumeric).
func ValidateProjectName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name cannot be empty")
	}
	if len(name) > 100 {
		return fmt.Errorf("project name %q exceeds 100 characters", name)
	}
	if !projectNameRegex.MatchString(name) {
		return fmt.Errorf("project name %q is invalid: must be 1-100 characters of lowercase letters, numbers, hyphens, or underscores", name)
	}
	return nil
}

// CreateProject creates a new unlinked static project on Vercel with static-compatible settings.
func (c *VercelClient) CreateProject(ctx context.Context, token, teamID, name string) (*VercelProject, error) {
	name = strings.TrimSpace(name)
	if err := ValidateProjectName(name); err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/v9/projects", c.BaseURL)
	if teamID != "" {
		reqURL += fmt.Sprintf("?teamId=%s", url.QueryEscape(teamID))
	}

	bodyData := map[string]interface{}{
		"name":            name,
		"framework":       nil,
		"buildCommand":    nil,
		"installCommand":  nil,
		"outputDirectory": nil,
		"rootDirectory":   nil,
	}

	data, err := json.Marshal(bodyData)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, &ProjectCreationError{Err: err}
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if readErr != nil {
		return nil, &ProjectCreationError{Err: readErr}
	}
	if len(body) > 2*1024*1024 {
		return nil, &ProjectCreationError{Err: fmt.Errorf("provider response too large")}
	}
	if resp.StatusCode >= 500 {
		return nil, &ProjectCreationError{Err: checkVercelResponse(resp.StatusCode, body)}
	}
	if err := checkVercelResponse(resp.StatusCode, body); err != nil {
		return nil, err
	}

	var p VercelProject
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, &ProjectCreationError{Err: err}
	}
	if p.ID == "" || p.Name == "" {
		return nil, &ProjectCreationError{Err: fmt.Errorf("provider returned incomplete project identity")}
	}
	return &p, nil
}

func (c *VercelClient) ListProjects(ctx context.Context, token, teamID string, limit int, until, since int64) (*VercelProjectsResponse, error) {
	if limit <= 0 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	values := url.Values{}
	values.Set("limit", strconv.Itoa(limit))
	if teamID != "" {
		values.Set("teamId", teamID)
	}
	if until > 0 {
		values.Set("until", strconv.FormatInt(until, 10))
	}
	if since > 0 {
		values.Set("since", strconv.FormatInt(since, 10))
	}

	reqURL := fmt.Sprintf("%s/v9/projects?%s", c.BaseURL, values.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if readErr != nil {
		return nil, readErr
	}
	if len(body) > 2*1024*1024 {
		return nil, fmt.Errorf("provider response too large")
	}
	if err := checkVercelResponse(resp.StatusCode, body); err != nil {
		return nil, err
	}

	var res VercelProjectsResponse
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	if res.Projects == nil {
		res.Projects = []VercelProject{}
	}
	return &res, nil
}

func (c *VercelClient) ListEnvVars(ctx context.Context, token, projectID, teamID string) ([]VercelEnvVar, error) {
	reqURL := fmt.Sprintf("%s/v10/projects/%s/env?decrypt=true", c.BaseURL, url.PathEscape(projectID))
	if teamID != "" {
		reqURL += fmt.Sprintf("&teamId=%s", url.QueryEscape(teamID))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if readErr != nil {
		return nil, readErr
	}
	if len(body) > 2*1024*1024 {
		return nil, fmt.Errorf("provider response too large")
	}
	if err := checkVercelResponse(resp.StatusCode, body); err != nil {
		return nil, err
	}

	var res struct {
		Envs []VercelEnvVar `json:"envs"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	if res.Envs == nil {
		return nil, fmt.Errorf("provider response missing environment list")
	}
	return res.Envs, nil
}

func (c *VercelClient) UpsertScopedEnvVar(ctx context.Context, token, projectID, teamID, key, value string, targets []string, gitBranch string) error {
	reqURL := fmt.Sprintf("%s/v9/projects/%s/env?upsert=true", c.BaseURL, url.PathEscape(projectID))
	if teamID != "" {
		reqURL += fmt.Sprintf("&teamId=%s", url.QueryEscape(teamID))
	}

	bodyData := map[string]interface{}{
		"key":    key,
		"value":  value,
		"type":   "plain",
		"target": targets,
	}
	if gitBranch != "" {
		bodyData["gitBranch"] = gitBranch
	}

	data, err := json.Marshal(bodyData)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if readErr != nil {
		return readErr
	}
	if len(body) > 2*1024*1024 {
		return fmt.Errorf("provider response too large")
	}
	return checkVercelResponse(resp.StatusCode, body)
}

func (c *VercelClient) GetLatestDeployment(ctx context.Context, token, projectID, teamID, target string) (*VercelDeployment, error) {
	return c.GetLatestDeploymentForBranch(ctx, token, projectID, teamID, target, "")
}

func (c *VercelClient) GetLatestDeploymentForBranch(ctx context.Context, token, projectID, teamID, target, branch string) (*VercelDeployment, error) {
	reqURL := fmt.Sprintf("%s/v6/deployments?projectId=%s&limit=20", c.BaseURL, url.QueryEscape(projectID))
	if teamID != "" {
		reqURL += fmt.Sprintf("&teamId=%s", url.QueryEscape(teamID))
	}
	if target != "" {
		reqURL += fmt.Sprintf("&target=%s", url.QueryEscape(target))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if readErr != nil {
		return nil, readErr
	}
	if len(body) > 2*1024*1024 {
		return nil, fmt.Errorf("provider response too large")
	}
	if err := checkVercelResponse(resp.StatusCode, body); err != nil {
		return nil, err
	}

	var res struct {
		Deployments []VercelDeployment `json:"deployments"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	if len(res.Deployments) == 0 {
		return nil, fmt.Errorf("no existing deployments found for target %s", target)
	}

	for i := range res.Deployments {
		d := &res.Deployments[i]
		if d.ReadyState != "READY" || d.DeploymentID() == "" {
			continue
		}
		ref := d.Meta["githubCommitRef"]
		if ref == "" {
			ref = d.Meta["gitlabCommitRef"]
		}
		if ref == "" {
			ref = d.Meta["bitbucketCommitRef"]
		}
		if ref == "" {
			ref = d.Meta["gitBranch"]
		}
		if branch == "" || ref == branch {
			return d, nil
		}
	}
	return nil, fmt.Errorf("no successful deployment for target %q and branch %q in the latest 20 deployments; deploy that branch in Vercel first", target, branch)

}

func (c *VercelClient) CreateDeployment(ctx context.Context, token, projectID, teamID, deploymentID, name, target string) (*CreateDeploymentResponse, error) {
	bodyData := map[string]interface{}{
		"name":         name,
		"project":      projectID,
		"deploymentId": deploymentID,
	}
	if target == "production" {
		bodyData["target"] = target
	}

	return c.createDeploymentBody(ctx, token, teamID, bodyData)
}

// A fresh Git deployment reads the current project environment instead of
// inheriting environment values from an old deploymentId.
func (c *VercelClient) CreateGitDeployment(ctx context.Context, token, projectID, teamID, name, target string, source GitSource) (*CreateDeploymentResponse, error) {
	return c.CreateGitDeploymentWithMeta(ctx, token, projectID, teamID, name, target, source, nil)
}

func (c *VercelClient) CreateGitDeploymentWithMeta(ctx context.Context, token, projectID, teamID, name, target string, source GitSource, meta map[string]string) (*CreateDeploymentResponse, error) {
	body := map[string]interface{}{"name": name, "project": projectID, "gitSource": source}
	if target == "production" {
		body["target"] = "production"
	}
	if len(meta) > 0 {
		body["meta"] = meta
	}
	dep, err := c.createDeploymentBody(ctx, token, teamID, body)
	if err != nil {
		return nil, &DeploymentCreationError{Err: err}
	}
	return dep, nil
}

func (c *VercelClient) createDeploymentBody(ctx context.Context, token, teamID string, bodyData map[string]interface{}) (*CreateDeploymentResponse, error) {
	reqURL := fmt.Sprintf("%s/v13/deployments", c.BaseURL)
	if teamID != "" {
		reqURL += fmt.Sprintf("?teamId=%s", url.QueryEscape(teamID))
	}

	data, err := json.Marshal(bodyData)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if readErr != nil {
		return nil, readErr
	}
	if len(body) > 2*1024*1024 {
		return nil, fmt.Errorf("provider response too large")
	}
	if err := checkVercelResponse(resp.StatusCode, body); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrVercelDeploy, err)
	}

	var d CreateDeploymentResponse
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, err
	}
	if d.DeploymentID() == "" {
		return nil, fmt.Errorf("%w: response missing deployment ID", ErrVercelDeploy)
	}
	return &d, nil
}

func (c *VercelClient) GetDeploymentStatus(ctx context.Context, token, deploymentID, teamID string) (*VercelDeploymentStatus, error) {
	reqURL := fmt.Sprintf("%s/v13/deployments/%s", c.BaseURL, url.PathEscape(deploymentID))
	if teamID != "" {
		reqURL += fmt.Sprintf("?teamId=%s", url.QueryEscape(teamID))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if readErr != nil {
		return nil, readErr
	}
	if len(body) > 2*1024*1024 {
		return nil, fmt.Errorf("provider response too large")
	}
	if err := checkVercelResponse(resp.StatusCode, body); err != nil {
		return nil, err
	}

	var s VercelDeploymentStatus
	if err := json.Unmarshal(body, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (c *VercelClient) ListDeployments(ctx context.Context, token, projectID, teamID string, limit int, until, since int64) (*ListDeploymentsResponse, error) {
	if limit <= 0 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	values := url.Values{}
	values.Set("limit", strconv.Itoa(limit))
	if projectID != "" {
		values.Set("projectId", projectID)
	}
	if teamID != "" {
		values.Set("teamId", teamID)
	}
	if until > 0 {
		values.Set("until", strconv.FormatInt(until, 10))
	}
	if since > 0 {
		values.Set("since", strconv.FormatInt(since, 10))
	}

	reqURL := fmt.Sprintf("%s/v6/deployments?%s", c.BaseURL, values.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if readErr != nil {
		return nil, readErr
	}
	if len(body) > 2*1024*1024 {
		return nil, fmt.Errorf("provider response too large")
	}
	if err := checkVercelResponse(resp.StatusCode, body); err != nil {
		return nil, err
	}

	var res ListDeploymentsResponse
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	if res.Deployments == nil {
		res.Deployments = []VercelDeployment{}
	}
	return &res, nil
}

func (c *VercelClient) GetDeploymentSource(ctx context.Context, token, id, teamID string) (map[string]interface{}, error) {
	endpoint := c.BaseURL + "/v13/deployments/" + url.PathEscape(id)
	if teamID != "" {
		endpoint += "?teamId=" + url.QueryEscape(teamID)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 2*1024*1024 {
		return nil, fmt.Errorf("provider response too large")
	}
	if err := checkVercelResponse(resp.StatusCode, data); err != nil {
		return nil, err
	}
	var deployment struct {
		GitSource map[string]interface{} `json:"gitSource"`
	}
	if err := json.Unmarshal(data, &deployment); err != nil {
		return nil, err
	}
	source := deployment.GitSource
	if source == nil || source["type"] == nil {
		return nil, fmt.Errorf("automatic environment sync requires a Git-linked Vercel deployment; no environment changes were made")
	}
	return source, nil
}
