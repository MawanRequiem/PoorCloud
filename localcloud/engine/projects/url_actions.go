package projects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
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
	ID                 string `json:"id"`
	Status             string `json:"status"`
	Message            string `json:"message,omitempty"`
	ConfigRevision     int64  `json:"configRevision"`
	EndpointGeneration int64  `json:"endpointGeneration"`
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

func sendEndpointWebhook(ctx context.Context, destination, endpoint string, network publicBackendProbeIO, current func() bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	target, addresses, err := vercel.ResolvePublicBackendURL(ctx, destination, network.lookupIP)
	if err != nil {
		return "failed", err // No request was sent.
	}
	port := target.Port()
	if port == "" {
		port = "443"
	}
	dial := network.dialContext
	if dial == nil {
		dial = (&net.Dialer{Timeout: 2 * time.Second}).DialContext
	}
	tr := &http.Transport{
		DisableKeepAlives: true, MaxResponseHeaderBytes: 32 << 10,
		TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 5 * time.Second,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: target.Hostname(), RootCAs: network.rootCAs},
		DialContext: func(dialCtx context.Context, protocol, address string) (net.Conn, error) {
			if address != net.JoinHostPort(target.Hostname(), port) {
				return nil, fmt.Errorf("webhook destination changed")
			}
			// Retry connection setup only. Never retransmit a POST after a write.
			for attempt := range 2 {
				for _, ip := range addresses {
					if ctx.Err() != nil || !current() {
						return nil, fmt.Errorf("webhook endpoint superseded")
					}
					conn, err := dial(dialCtx, protocol, net.JoinHostPort(ip.IP.String(), port))
					if err == nil {
						return conn, nil
					}
				}
				if attempt == 0 {
					timer := time.NewTimer(200 * time.Millisecond)
					select {
					case <-ctx.Done():
						timer.Stop()
						return nil, ctx.Err()
					case <-timer.C:
					}
				}
			}
			return nil, fmt.Errorf("webhook destination unavailable")
		},
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	body, _ := json.Marshal(map[string]string{"url": endpoint})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return "failed", err
	}
	if ctx.Err() != nil || !current() {
		return "blocked", fmt.Errorf("webhook endpoint superseded")
	}
	req.Header.Set("Content-Type", "application/json")
	var connected atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}
	response, err := client.Do(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
	if err != nil {
		if !connected.Load() {
			return "failed", fmt.Errorf("webhook connection could not be established")
		}
		return "unknown", fmt.Errorf("webhook did not return a response; verify delivery before retrying")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "unknown", fmt.Errorf("webhook returned HTTP %d; verify delivery before retrying", response.StatusCode)
	}
	return "succeeded", nil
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

// ReconcileURLAction records an operator-verified outcome. It does not send a
// webhook; a separately requested run consumes the retryable record.
func ReconcileURLAction(id, actionID string, revision, generation int64, delivered bool) error {
	token, err := AcquireProjectAdmission(id, "URL action reconciliation")
	if err != nil {
		return err
	}
	defer token.Release()
	p, err := SnapshotProject(id)
	if err != nil {
		return err
	}
	if p.ConfigRevision != revision || p.EndpointGeneration != generation || p.PublicHealth.Status != "healthy" {
		return fmt.Errorf("endpoint or settings changed; reload before reconciling")
	}
	found := false
	for _, action := range p.Config.URLActions {
		if action.ID == actionID && action.Kind == "webhook" {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("webhook action no longer configured")
	}
	storage, err := core.GetStorageDir()
	if err != nil {
		return err
	}
	path := urlActionRecordPath(filepath.Join(storage, "url-actions"), p, actionID)
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read uncertain action record: %w", err)
	}
	var result URLActionResult
	if err := json.Unmarshal(data, &result); err != nil || result.ID != actionID || result.Status != "unknown" && result.Status != "running" {
		return fmt.Errorf("action does not have an uncertain delivery")
	}
	if delivered {
		result.Status = "succeeded"
		result.Message = "Delivery verified by operator"
	} else {
		result.Status = "failed"
		result.Message = "Non-delivery verified by operator"
	}
	data, err = json.Marshal(result)
	if err != nil {
		return err
	}
	return writeURLActionRecord(path, data)
}

func urlActionRecordPath(dir string, p *Project, actionID string) string {
	identity := fmt.Sprintf("%s:%s:%d:%d:%s:%s", p.ProjectID, p.RunID, p.ConfigRevision, p.EndpointGeneration, actionID, p.PublicHealth.URL)
	return filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(identity))))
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
		r := URLActionResult{ID: a.ID, ConfigRevision: p.ConfigRevision, EndpointGeneration: p.EndpointGeneration}
		path := urlActionRecordPath(dir, p, a.ID)
		if old, e := os.ReadFile(path); e == nil {
			if json.Unmarshal(old, &r) != nil {
				return nil, fmt.Errorf("URL action journal unreadable")
			}
			r.ConfigRevision, r.EndpointGeneration = p.ConfigRevision, p.EndpointGeneration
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
		r.Status, r.Message = "succeeded", ""
		if a.Kind == "env" {
			err = updateEndpointEnv(roots, a, endpoint)
			if err != nil {
				r.Status = "failed"
			}
		} else {
			r.Status, err = sendEndpointWebhook(ctx, a.Destination, endpoint, publicBackendProbeIO{}, valid)
		}
		if err != nil {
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
