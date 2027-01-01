package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"localcloud/engine/core"
)

// DockerComposeStackAction targets only fresh full container IDs with matching
// PoorCloud receipts. Compose itself is never invoked for lifecycle changes.
func DockerComposeStackAction(ctx context.Context, object DockerObject, action string) error {
	return dockerComposeStackActionWithAdmission(ctx, object, action, dockerRunner(dockerCommand), verifyDockerComposeReceipt, true)
}

func verifyDockerComposeReceipt(daemon, endpoint, id, runID string) error {
	d, err := loadDockerComposeReceipt(daemon, endpoint, id, runID)
	if err != nil {
		return err
	}
	return verifyComposeReceiptState(d)
}

func loadDockerComposeReceipt(daemon, endpoint, id, runID string) (dockerRun, error) {
	suffix, prefixed := strings.CutPrefix(runID, "svc_")
	parsed, err := uuid.Parse(suffix)
	if !prefixed || err != nil || parsed.String() != suffix {
		return dockerRun{}, fmt.Errorf("Compose stack contains a container without verified PoorCloud ownership")
	}
	storage, err := core.GetStorageDir()
	if err != nil {
		return dockerRun{}, err
	}
	root, err := os.OpenRoot(filepath.Join(storage, "docker-runs"))
	if err != nil {
		return dockerRun{}, fmt.Errorf("cannot open Docker receipts: %w", err)
	}
	defer root.Close()
	name := runID + ".json"
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return dockerRun{}, fmt.Errorf("no regular Docker receipt for this container")
	}
	file, err := root.Open(name)
	if err != nil {
		return dockerRun{}, err
	}
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	file.Close()
	var d dockerRun
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &d) != nil || d.RunID != runID || d.Endpoint != endpoint || d.Daemon != daemon || daemon == "" || d.ID != id || !dockerFullID.MatchString(id) || d.ProjectID == "" || d.ServiceID == "" || !dockerFullID.MatchString(d.Fingerprint) {
		return dockerRun{}, fmt.Errorf("Docker receipt does not match the selected container")
	}
	return d, nil
}

func verifyComposeReceiptState(d dockerRun) error {
	registry.mu.RLock()
	project := registry.projects[d.ProjectID]
	var active bool
	if project != nil {
		if service := project.serviceRuns[d.ServiceID]; service != nil {
			active = service.runID == d.RunID && service.docker != nil
		}
	}
	registry.mu.RUnlock()
	if active {
		return fmt.Errorf("Compose stack belongs to an active project; use that project's controls")
	}
	return nil
}

// discoverDockerComposeMembers returns nil IDs for discovery or membership errors.
// Ownership errors return all verified member IDs so inventory can display them;
// lifecycle callers must reject every error before mutating the stack.
func discoverDockerComposeMembers(ctx context.Context, object DockerObject, daemon string, run dockerRunner, receipt func(daemon, endpoint, id, runID string) error) ([]string, error) {
	return discoverDockerComposeMembersWithPolicy(ctx, object, daemon, run, func(daemon, endpoint, id, runID string) error {
		if !strings.HasPrefix(runID, "svc_") {
			return fmt.Errorf("Compose stack contains a container without verified PoorCloud ownership")
		}
		return receipt(daemon, endpoint, id, runID)
	})
}

func discoverDockerComposeMembersWithPolicy(ctx context.Context, object DockerObject, daemon string, run dockerRunner, policy func(daemon, endpoint, id, runID string) error) ([]string, error) {
	endpoint, err := run.endpoint(ctx)
	if err != nil {
		return nil, err
	}
	if !localDockerEndpoint(endpoint) {
		return nil, fmt.Errorf("Compose lifecycle requires a local Docker daemon")
	}
	current, err := run.daemonIdentity(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if current != daemon || checkDockerDaemon(object, current) != nil {
		return nil, fmt.Errorf("Docker daemon changed; refresh inventory")
	}
	data, err := run(ctx, "--host", endpoint, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+object.ID, "--format", "{{.ID}}")
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(data))
	if len(ids) == 0 || len(ids) > 128 {
		return nil, fmt.Errorf("Compose stack has no actionable containers or exceeds the safety limit")
	}
	for _, id := range ids {
		if !dockerFullID.MatchString(id) {
			return nil, fmt.Errorf("Compose stack inventory returned an invalid container identity")
		}
	}
	slices.Sort(ids)
	if len(slices.Compact(ids)) != len(ids) {
		return nil, fmt.Errorf("Compose stack inventory returned duplicate containers")
	}
	var ownershipErr error
	for _, id := range ids {
		current, err = run.daemonIdentity(ctx, endpoint)
		if err != nil {
			return nil, err
		}
		if current != daemon {
			return nil, fmt.Errorf("Docker daemon changed; refresh inventory")
		}
		inspect, err := run(ctx, "--host", endpoint, "container", "inspect", "--format", `{{.Id}}|{{index .Config.Labels "io.poorcloud.run"}}|{{index .Config.Labels "com.docker.compose.project"}}`, id)
		if err != nil {
			return nil, err
		}
		inspectedID, labels, _ := strings.Cut(strings.TrimSpace(string(inspect)), "|")
		runID, composeProject, _ := strings.Cut(labels, "|")
		if inspectedID != id || composeProject != object.ID {
			return nil, fmt.Errorf("Compose stack inventory returned a mismatched container identity")
		}
		if err := policy(daemon, endpoint, id, runID); err != nil && ownershipErr == nil {
			ownershipErr = err
		}
	}
	return ids, ownershipErr
}

func dockerComposeStackAction(ctx context.Context, object DockerObject, action string, run dockerRunner, receipt func(daemon, endpoint, id, runID string) error) error {
	return dockerComposeStackActionWithAdmission(ctx, object, action, run, receipt, false)
}

func dockerComposeStackActionWithAdmission(ctx context.Context, object DockerObject, action string, run dockerRunner, receipt func(daemon, endpoint, id, runID string) error, useAdmission bool) error {
	dockerLinkMu.Lock()
	defer dockerLinkMu.Unlock()
	leases := make(map[string]*ProjectAdmissionToken)
	defer func() {
		for _, token := range leases {
			token.Release()
		}
	}()
	verifyReceipt := func(daemon, endpoint, id, runID string) error {
		if !useAdmission {
			return receipt(daemon, endpoint, id, runID)
		}
		loaded, err := loadDockerComposeReceipt(daemon, endpoint, id, runID)
		if err != nil {
			return err
		}
		projectID := loaded.ProjectID
		if _, ok := leases[projectID]; !ok {
			token, acquireErr := AcquireProjectAdmission(projectID, "Compose receipt lifecycle")
			if acquireErr != nil {
				return acquireErr
			}
			leases[projectID] = token
		}
		loaded, err = loadDockerComposeReceipt(daemon, endpoint, id, runID)
		if err != nil {
			return err
		}
		if loaded.ProjectID != projectID {
			return fmt.Errorf("Docker receipt project changed during admission")
		}
		return verifyComposeReceiptState(loaded)
	}
	if object.Kind != "compose" || object.ID == "" || len(object.ID) > 128 || strings.HasPrefix(object.ID, "-") || strings.ContainsAny(object.ID, "\x00\r\n") || object.Daemon == "" || action != "start" && action != "stop" {
		return fmt.Errorf("invalid Compose stack identity or action")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	endpoint, err := run.endpoint(ctx)
	if err != nil {
		return err
	}
	if !localDockerEndpoint(endpoint) {
		return fmt.Errorf("Compose lifecycle requires a local Docker daemon")
	}
	verifyDaemon := func() error {
		current, err := run.daemonIdentity(ctx, endpoint)
		if err != nil {
			return err
		}
		return checkDockerDaemon(object, current)
	}
	if err := verifyDaemon(); err != nil {
		return err
	}
	ids, err := discoverDockerComposeMembers(ctx, object, object.Daemon, run, verifyReceipt)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := checkDockerActionTarget(DockerObject{Kind: "container", ID: id, Daemon: object.Daemon}, action); err != nil {
			return err
		}
	}
	if err := verifyDaemon(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := verifyDaemon(); err != nil {
			return err
		}
		inspect, err := run(ctx, "--host", endpoint, "container", "inspect", "--format", `{{.Id}}|{{index .Config.Labels "io.poorcloud.run"}}|{{index .Config.Labels "com.docker.compose.project"}}`, id)
		if err != nil {
			return err
		}
		inspectedID, labels, _ := strings.Cut(strings.TrimSpace(string(inspect)), "|")
		runID, composeProject, _ := strings.Cut(labels, "|")
		if inspectedID != id || composeProject != object.ID || !strings.HasPrefix(runID, "svc_") {
			return fmt.Errorf("Compose stack ownership changed; refresh inventory")
		}
		if err := verifyReceipt(object.Daemon, endpoint, id, runID); err != nil {
			return err
		}
		if err := verifyDaemon(); err != nil {
			return err
		}
		if _, err := run(ctx, "--host", endpoint, "container", action, id); err != nil {
			return err
		}
	}
	return verifyDaemon()
}
