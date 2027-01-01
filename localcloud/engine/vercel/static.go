package vercel

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	maxStaticFiles = 10000
	maxStaticBytes = 100 * 1024 * 1024
	maxStaticFile  = 25 * 1024 * 1024
)

// StaticUploadFile is one in-memory static file, maintained for testing and
// legacy compatibility. Production callers should use StaticFileEntry to avoid
// materializing the artifact a second time in memory.
type StaticUploadFile struct {
	Path string
	Data []byte
}

// StaticFileEntry represents a single static file backed by a stream provider.
type StaticFileEntry struct {
	Path string
	Size int64
	Open func() (io.ReadCloser, error)
}

type StaticDeploymentOptions struct {
	Token     string
	ProjectID string
	TeamID    string
	Name      string
	Target    string // preview (default) or production
	Files     []StaticUploadFile
}

type StaticStreamedDeploymentOptions struct {
	Token      string
	ProjectID  string
	TeamID     string
	Name       string
	Target     string // preview (default) or production
	SPARouting bool   // true enables engine-generated SPA routing rules
	Files      []StaticFileEntry
	Meta       map[string]string
}

type StaticDeploymentResult struct {
	DeploymentID  string `json:"deploymentID"`
	DeploymentURL string `json:"deploymentURL"`
	Status        string `json:"status"`
	FileCount     int    `json:"fileCount"`
	TotalBytes    int64  `json:"totalBytes"`
}

// DeployStatic uploads content-addressed bytes and creates a Vercel
// deployment using in-memory byte slices. Production callers should use
// DeployStaticStreamed with lease-backed file readers.
func (c *VercelClient) DeployStatic(ctx context.Context, opts StaticDeploymentOptions) (*StaticDeploymentResult, error) {
	entries := make([]StaticFileEntry, len(opts.Files))
	for i, f := range opts.Files {
		data := f.Data
		entries[i] = StaticFileEntry{
			Path: f.Path,
			Size: int64(len(f.Data)),
			Open: func() (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(data)), nil
			},
		}
	}
	return c.DeployStaticStreamed(ctx, StaticStreamedDeploymentOptions{
		Token:      opts.Token,
		ProjectID:  opts.ProjectID,
		TeamID:     opts.TeamID,
		Name:       opts.Name,
		Target:     opts.Target,
		SPARouting: false,
		Files:      entries,
	})
}

// DeployStaticStreamed uploads content-addressed bytes streamed directly from
// leased artifact storage without whole-artifact in-memory buffering, verifies
// project compatibility before and after upload, enforces engine-generated SPA
// routing, and creates a Vercel deployment.
func (c *VercelClient) DeployStaticStreamed(ctx context.Context, opts StaticStreamedDeploymentOptions) (*StaticDeploymentResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil || c.HTTPClient == nil {
		c = defaultClient
	}
	if strings.TrimSpace(opts.Token) == "" {
		return nil, fmt.Errorf("Vercel token is required")
	}
	if strings.TrimSpace(opts.ProjectID) == "" {
		return nil, fmt.Errorf("Vercel project ID is required")
	}
	if opts.Target == "" {
		opts.Target = "preview"
	}
	if opts.Target != "preview" && opts.Target != "production" {
		return nil, fmt.Errorf("invalid static deployment target %q", opts.Target)
	}
	if len(opts.Files) == 0 || len(opts.Files) > maxStaticFiles {
		return nil, fmt.Errorf("static deployment must contain between 1 and %d files", maxStaticFiles)
	}

	files := append([]StaticFileEntry(nil), opts.Files...)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })

	seen := make(map[string]struct{}, len(files))
	var total int64
	for i, file := range files {
		clean, err := ValidateStaticUploadPath(file.Path)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[clean]; exists {
			return nil, fmt.Errorf("duplicate static path %q", clean)
		}
		seen[clean] = struct{}{}
		files[i].Path = clean

		if file.Size < 0 || file.Size > maxStaticFile {
			return nil, fmt.Errorf("static file %s exceeds %d bytes", clean, maxStaticFile)
		}
		if total > maxStaticBytes-file.Size {
			return nil, fmt.Errorf("static deployment exceeds %d bytes", maxStaticBytes)
		}
		total += file.Size
		if file.Open == nil {
			return nil, fmt.Errorf("missing stream reader for %s", clean)
		}
	}

	// 1. Initial compatibility check: finish all local validation before the first provider call.
	project, err := c.GetProject(ctx, opts.Token, opts.ProjectID, opts.TeamID)
	if err != nil {
		return nil, fmt.Errorf("verify static project: %w", err)
	}
	if project.ID == "" || project.Name == "" {
		return nil, fmt.Errorf("provider returned incomplete project identity")
	}
	if project.Link != nil || project.Framework != "" || project.BuildCommand != "" || project.InstallCommand != "" || project.RootDirectory != "" || project.OutputDirectory != "" {
		return nil, fmt.Errorf("direct static delivery requires an unlinked static project without framework, build, install, root, or output overrides; use Git delivery for this project")
	}
	if opts.Name != "" && opts.Name != project.Name {
		return nil, fmt.Errorf("static deployment name must match the selected project")
	}

	// 2. Stream-calculate SHA-1 digests using a bounded buffer (holding no mutexes).
	type uniqueUpload struct {
		sha   string
		size  int64
		entry StaticFileEntry
	}
	refs := make([]map[string]interface{}, len(files))
	uniqueMap := make(map[string]*uniqueUpload)
	var uniqueList []*uniqueUpload

	buf := make([]byte, 32*1024)
	for i, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		sha, err := computeStreamSHA1(file, buf)
		if err != nil {
			return nil, fmt.Errorf("hash %s: %w", file.Path, err)
		}
		refs[i] = map[string]interface{}{"file": file.Path, "sha": sha, "size": file.Size}
		key := sha + ":" + strconv.FormatInt(file.Size, 10)
		if _, exists := uniqueMap[key]; !exists {
			item := &uniqueUpload{sha: sha, size: file.Size, entry: file}
			uniqueMap[key] = item
			uniqueList = append(uniqueList, item)
		}
	}

	// 3. Sequentially upload unique content-addressed files with cancellable retry.
	for _, item := range uniqueList {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := c.uploadStaticFileEntryWithRetry(ctx, opts.Token, opts.TeamID, item.sha, item.size, item.entry.Open); err != nil {
			return nil, fmt.Errorf("upload %s: %w", item.entry.Path, err)
		}
	}

	// 4. Recheck project settings immediately before creation to detect concurrent link/framework changes.
	recheck, err := c.GetProject(ctx, opts.Token, opts.ProjectID, opts.TeamID)
	if err != nil {
		return nil, fmt.Errorf("recheck static project: %w", err)
	}
	if recheck.Link != nil || recheck.Framework != "" || recheck.BuildCommand != "" || recheck.InstallCommand != "" || recheck.RootDirectory != "" || recheck.OutputDirectory != "" {
		return nil, fmt.Errorf("project settings changed during upload; direct static delivery requires an unlinked static project")
	}

	// 5. Construct deployment body with static settings and optional SPA routing rules.
	body := map[string]interface{}{
		"name":    project.Name,
		"project": project.ID,
		"files":   refs,
		"projectSettings": map[string]interface{}{
			"framework":       nil,
			"buildCommand":    "",
			"installCommand":  "",
			"outputDirectory": nil,
			"rootDirectory":   nil,
		},
	}
	if opts.Target == "production" {
		body["target"] = "production"
	}
	if len(opts.Meta) > 0 {
		body["meta"] = opts.Meta
	}
	if opts.SPARouting {
		body["routes"] = []map[string]interface{}{
			{"handle": "filesystem"},
			{"src": "^/api(/.*)?$", "status": 404},
			{"src": "^/.*\\.(?:js|css|png|jpg|jpeg|gif|svg|ico|webp|woff|woff2|ttf|eot|json|map)$", "status": 404},
			{"src": "^/.*$", "dest": "/index.html"},
		}
	}

	created, err := c.createDeploymentBody(ctx, opts.Token, opts.TeamID, body)
	if err != nil {
		return nil, &DeploymentCreationError{Err: err}
	}
	status := created.ReadyState
	if status == "" {
		status = "QUEUED"
	}
	return &StaticDeploymentResult{
		DeploymentID:  created.DeploymentID(),
		DeploymentURL: created.URL,
		Status:        status,
		FileCount:     len(files),
		TotalBytes:    total,
	}, nil
}

func computeStreamSHA1(entry StaticFileEntry, buf []byte) (string, error) {
	rc, err := entry.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	hasher := sha1.New()
	n, err := io.CopyBuffer(hasher, rc, buf)
	if err != nil {
		return "", err
	}
	if n != entry.Size {
		return "", fmt.Errorf("expected %d bytes, read %d", entry.Size, n)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func (c *VercelClient) uploadStaticFileEntryWithRetry(ctx context.Context, token, teamID, sha string, size int64, open func() (io.ReadCloser, error)) error {
	var lastErr error
	backoffs := []time.Duration{100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond}
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoffs[attempt-1]):
			}
		}
		rc, err := open()
		if err != nil {
			return fmt.Errorf("open file stream: %w", err)
		}
		err = c.uploadStaticFileStream(ctx, token, teamID, sha, size, rc)
		rc.Close()
		if err == nil {
			return nil
		}
		lastErr = err
		if ctx.Err() != nil || errors.Is(err, ErrVercelAuth) || errors.Is(err, ErrVercelForbidden) {
			return err
		}
	}
	return fmt.Errorf("upload failed after 3 attempts: %w", lastErr)
}

func (c *VercelClient) uploadStaticFileStream(ctx context.Context, token, teamID, sha string, size int64, rc io.Reader) error {
	endpoint := c.BaseURL + "/v2/files"
	if teamID != "" {
		endpoint += "?teamId=" + url.QueryEscape(teamID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, rc)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("x-vercel-digest", sha)
	req.Header.Set("x-vercel-size", strconv.FormatInt(size, 10))
	req.ContentLength = size

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024+1))
	if err != nil {
		return err
	}
	if len(body) > 64*1024 {
		return fmt.Errorf("provider response too large")
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		if err := checkVercelResponse(resp.StatusCode, body); err != nil {
			return err
		}
		return fmt.Errorf("unexpected file upload status %d", resp.StatusCode)
	}
	return checkVercelResponse(resp.StatusCode, body)
}

// ValidateStaticUploadPath validates that a static bundle file path is safe,
// relative, portable, and free of secret/configuration/server files.
func ValidateStaticUploadPath(value string) (string, error) {
	if value == "" || strings.ContainsAny(value, "\\:\x00\r\n") || strings.HasPrefix(value, "/") {
		return "", fmt.Errorf("invalid static output path")
	}
	for _, part := range strings.Split(value, "/") {
		lower := strings.ToLower(part)
		if part == "" || part == "." || part == ".." || (strings.HasPrefix(lower, ".") && lower != ".well-known") {
			return "", fmt.Errorf("invalid or private static output path %q", value)
		}
		if lower == ".next" || strings.HasPrefix(lower, ".next") {
			return "", fmt.Errorf("SSR or Next.js build output in static path %q; use Git delivery", value)
		}
		if lower == "node_modules" || lower == "vendor" || lower == "id_rsa" || lower == "id_ed25519" ||
			lower == "vercel.json" || lower == "package.json" || lower == "package-lock.json" ||
			lower == "tsconfig.json" || lower == "composer.json" || lower == "composer.lock" {
			return "", fmt.Errorf("private or executable configuration in static output path %q", value)
		}
		if strings.HasPrefix(lower, ".env") {
			return "", fmt.Errorf("environment configuration in static output path %q", value)
		}
		for _, suffix := range []string{".map", ".pem", ".key", ".p12", ".pfx", ".crt", ".php"} {
			if strings.HasSuffix(lower, suffix) {
				return "", fmt.Errorf("private file or server source in static output path %q", value)
			}
		}
	}
	return value, nil
}
