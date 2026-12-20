package projects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"localcloud/engine/core"
	"localcloud/engine/vercel"
)

type URLAction struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Path        string `json:"path,omitempty"`
	Key         string `json:"key,omitempty"`
	Destination string `json:"destination,omitempty"`
}

type URLActionResult struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

var envActionKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validateURLActions(actions []URLAction) error {
	if len(actions) > 16 {
		return fmt.Errorf("at most 16 URL actions are supported")
	}
	seen := make(map[string]bool, len(actions))
	for _, a := range actions {
		if a.ID == "" || len(a.ID) > 128 || seen[a.ID] {
			return fmt.Errorf("URL action IDs must be unique")
		}
		seen[a.ID] = true
		switch a.Kind {
		case "env":
			if !filepath.IsAbs(a.Path) || !envActionKey.MatchString(a.Key) {
				return fmt.Errorf("select an absolute environment file and exact variable name")
			}
		case "webhook":
			if err := vercel.ValidateBackendURL(a.Destination); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported URL action kind")
		}
	}
	return nil
}

func updateEndpointEnv(roots []string, a URLAction, endpoint string) error {
	if err := vercel.ValidateBackendURL(endpoint); err != nil {
		return err
	}
	if strings.ContainsAny(endpoint, "'$`\"") {
		return fmt.Errorf("endpoint cannot be represented as a literal environment value")
	}
	if !envActionKey.MatchString(a.Key) {
		return fmt.Errorf("invalid environment key")
	}
	absolute, err := filepath.Abs(a.Path)
	if err != nil {
		return err
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return err
	}
	if canonical != absolute {
		return fmt.Errorf("symbolic link environment files are not allowed")
	}
	var root string
	for _, allowed := range roots {
		real, e := filepath.EvalSymlinks(allowed)
		if e == nil && pathEqualOrWithin(real, canonical) {
			root = real
			break
		}
	}
	if root == "" {
		return fmt.Errorf("environment file is outside authorized roots")
	}
	relative, err := filepath.Rel(root, canonical)
	if err != nil {
		return err
	}
	opened, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer opened.Close()
	file, err := opened.Open(relative)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		file.Close()
		return fmt.Errorf("environment file must be regular and at most 1 MiB")
	}
	original, err := io.ReadAll(io.LimitReader(file, 1<<20+1))
	file.Close()
	if err != nil {
		return err
	}
	if len(original) > 1<<20 {
		return fmt.Errorf("environment file too large")
	}
	if bytes.ContainsRune(original, 0) {
		return fmt.Errorf("environment file contains NUL bytes")
	}
	lines := strings.Split(string(original), "\n")
	count := 0
	for i, line := range lines {
		value := strings.TrimSuffix(line, "\r")
		key, _, ok := strings.Cut(value, "=")
		if !ok || strings.TrimSpace(key) != a.Key {
			continue
		}
		count++
		lines[i] = key + "=" + endpoint
		if strings.HasSuffix(line, "\r") {
			lines[i] += "\r"
		}
	}
	if count != 1 {
		return fmt.Errorf("expected exactly one assignment for %s", a.Key)
	}
	current, err := opened.ReadFile(relative)
	if err != nil || !bytes.Equal(current, original) {
		return fmt.Errorf("environment file changed during review")
	}
	relTmp := filepath.Join(filepath.Dir(relative), ".poorcloud-env-"+uuid.NewString())
	tmp, err := opened.OpenFile(relTmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer opened.Remove(relTmp)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(strings.Join(lines, "\n")); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return opened.Rename(relTmp, relative)
}

func sendEndpointWebhook(ctx context.Context, destination, endpoint string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	target, addresses, err := vercel.ResolvePublicBackendURL(ctx, destination, nil)
	if err != nil {
		return err
	}
	port := target.Port()
	if port == "" {
		port = "443"
	}
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, MaxResponseHeaderBytes: 32 << 10, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 5 * time.Second, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != net.JoinHostPort(target.Hostname(), port) {
			return nil, fmt.Errorf("webhook destination changed")
		}
		var dialer net.Dialer
		for _, ip := range addresses {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, fmt.Errorf("webhook destination unavailable")
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	body, _ := json.Marshal(map[string]string{"url": endpoint})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("webhook outcome unknown: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", response.StatusCode)
	}
	return nil
}

func writeURLActionRecord(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".action-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// RunURLActions runs only explicit saved actions for the current verified URL.
// A durable marker precedes remote side effects; ambiguous webhooks are never
// replayed automatically. Successful local actions are also skipped on retry.
func RunURLActions(ctx context.Context, id string, expectedRevision int64) ([]URLActionResult, error) {
	token, err := AcquireProjectAdmission(id, "URL actions")
	if err != nil {
		return nil, err
	}
	defer token.Release()
	p, err := SnapshotProject(id)
	if err != nil {
		return nil, err
	}
	if p.ConfigRevision != expectedRevision || p.PublicHealth.Status != "healthy" || p.PublicHealth.URL == "" {
		return nil, fmt.Errorf("verify the current public endpoint and settings first")
	}
	endpoint := p.PublicHealth.URL
	storage, err := core.GetStorageDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(storage, "url-actions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	valid := func() bool {
		current, e := SnapshotProject(id)
		return e == nil && current.RunID == p.RunID && current.ConfigRevision == p.ConfigRevision && current.EndpointGeneration == p.EndpointGeneration && current.PublicHealth.Status == "healthy" && current.PublicHealth.URL == endpoint
	}
	roots := p.Config.AuthorizedRoots
	if len(roots) == 0 {
		roots = []string{p.Config.Run.ProjectPath}
	}
	results := make([]URLActionResult, 0, len(p.Config.URLActions))
	for _, a := range p.Config.URLActions {
		r := URLActionResult{ID: a.ID}
		path := filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%d:%s:%s", id, p.RunID, p.ConfigRevision, p.EndpointGeneration, a.ID, endpoint)))))
		if old, e := os.ReadFile(path); e == nil {
			if json.Unmarshal(old, &r) != nil {
				return nil, fmt.Errorf("URL action journal unreadable")
			}
			if r.Status == "running" {
				r.Status = "unknown"
			}
			if r.Status == "succeeded" || r.Status == "unknown" {
				results = append(results, r)
				continue
			}
		} else if !os.IsNotExist(e) {
			return nil, e
		}
		if ctx.Err() != nil || !valid() {
			r.Status = "blocked"
			r.Message = "endpoint changed or operation canceled"
			results = append(results, r)
			continue
		}
		r.Status = "running"
		encoded, _ := json.Marshal(r)
		if err := writeURLActionRecord(path, encoded); err != nil {
			return nil, err
		}
		if a.Kind == "env" {
			err = updateEndpointEnv(roots, a, endpoint)
		} else {
			err = sendEndpointWebhook(ctx, a.Destination, endpoint)
		}
		r.Status = "succeeded"
		if err != nil {
			r.Status = "failed"
			if a.Kind == "webhook" {
				r.Status = "unknown"
			}
			r.Message = err.Error()
		}
		encoded, _ = json.Marshal(r)
		if err := writeURLActionRecord(path, encoded); err != nil {
			return nil, err
		}
		results = append(results, r)
	}
	return results, nil
}
