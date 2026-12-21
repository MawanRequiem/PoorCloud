package projects

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"localcloud/engine/core"
	"localcloud/engine/process"
)

type GitUpdate struct {
	ReviewID           string   `json:"reviewID"`
	ProjectID          string   `json:"projectID"`
	ServiceIDs         []string `json:"serviceIDs"`
	ConfigRevision     int64    `json:"configRevision"`
	Root               string   `json:"root"`
	Branch             string   `json:"branch"`
	Remote             string   `json:"remote"`
	Current            string   `json:"current"`
	Incoming           string   `json:"incoming"`
	ChangeSummary      string   `json:"changeSummary,omitempty"`
	DependencyInstalls []string `json:"dependencyInstalls,omitempty"`
}

var gitReviews = struct {
	sync.Mutex
	byID map[string]GitUpdate
}{byID: make(map[string]GitUpdate)}

var gitRevision = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
var gitRemoteName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func gitOutput(ctx context.Context, root string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "protocol.ext.allow=never", "-c", "protocol.file.allow=never"}, args...)...)
	cmd.Dir = root
	// Do not send provider tokens or caller Git overrides to subprocesses.
	for _, key := range []string{"PATH", "SystemRoot", "SYSTEMDRIVE", "USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP", "LANG", "LC_ALL", "SSH_AUTH_SOCK"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s failed: %w", args[0], err)
	}
	if len(out) > 1<<20 {
		return "", fmt.Errorf("git output exceeded review limit")
	}
	return strings.TrimSpace(string(out)), nil
}

// CloneGitWorkspace checks out the approved branch into an empty folder. It
// never starts project scripts, initializes submodules or accepts URL tokens.
func CloneGitWorkspace(ctx context.Context, root, address, branch string) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path == "" || strings.ContainsAny(address, "?#\\\x00\r\n\t ") {
		return fmt.Errorf("repository URL must be HTTPS without credentials, query, or fragment")
	}
	if branch == "" || strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, "\x00\r\n") {
		return fmt.Errorf("select a valid branch")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		return fmt.Errorf("select an empty folder for the checkout")
	}
	if _, err := gitOutput(ctx, root, "check-ref-format", "refs/heads/"+branch); err != nil {
		return fmt.Errorf("invalid branch")
	}
	_, err = gitOutput(ctx, root, "-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "http.followRedirects=false", "clone", "--single-branch", "--no-tags", "--no-recurse-submodules", "--branch", branch, "--", address, ".")
	if err != nil {
		return fmt.Errorf("clone failed; check repository URL, branch, and local Git credentials: %w", err)
	}
	return nil
}

func gitCheckout(ctx context.Context, root, branch string) (string, error) {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return "", fmt.Errorf("select a branch")
	}
	current, err := gitOutput(ctx, root, "symbolic-ref", "--short", "HEAD")
	if err != nil || current != branch {
		return "", fmt.Errorf("checkout is not on the approved branch")
	}
	dirty, err := gitOutput(ctx, root, "status", "--porcelain=v1", "--untracked-files=normal")
	if err != nil {
		return "", err
	}
	if dirty != "" {
		return "", fmt.Errorf("checkout has uncommitted changes; commit or stash them yourself")
	}
	return gitOutput(ctx, root, "rev-parse", "HEAD")
}

func prepareGitUpdate(ctx context.Context, root, branch, remote string) (GitUpdate, error) {
	if !gitRemoteName.MatchString(remote) {
		return GitUpdate{}, fmt.Errorf("invalid remote name")
	}
	if _, err := gitOutput(ctx, root, "check-ref-format", "refs/heads/"+branch); err != nil {
		return GitUpdate{}, fmt.Errorf("invalid branch")
	}
	top, err := gitOutput(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		return GitUpdate{}, err
	}
	top = filepath.Clean(filepath.FromSlash(top))
	current, err := gitCheckout(ctx, top, branch)
	if err != nil {
		return GitUpdate{}, err
	}
	// Fetch only the chosen branch. Local file remotes are allowed only for
	// explicitly selected local repositories, not arbitrary transport helpers.
	remoteURL, err := gitOutput(ctx, top, "remote", "get-url", remote)
	if err != nil {
		return GitUpdate{}, err
	}
	fetchArgs := []string{"fetch", "--no-tags", "--no-recurse-submodules", remote, "refs/heads/" + branch}
	if filepath.IsAbs(filepath.FromSlash(remoteURL)) {
		fetchArgs = append([]string{"-c", "protocol.file.allow=always"}, fetchArgs...)
	}
	if _, err := gitOutput(ctx, top, fetchArgs...); err != nil {
		return GitUpdate{}, err
	}
	incoming, err := gitOutput(ctx, top, "rev-parse", "FETCH_HEAD")
	if err != nil {
		return GitUpdate{}, err
	}
	if !gitRevision.MatchString(current) || !gitRevision.MatchString(incoming) {
		return GitUpdate{}, fmt.Errorf("invalid commit identity")
	}
	if _, err := gitOutput(ctx, top, "merge-base", "--is-ancestor", current, incoming); err != nil {
		return GitUpdate{}, fmt.Errorf("incoming commit is not a fast-forward")
	}
	review := GitUpdate{Root: top, Branch: branch, Remote: remote, Current: current, Incoming: incoming}
	if current != incoming {
		review.ChangeSummary, err = gitOutput(ctx, top, "diff", "--no-ext-diff", "--no-textconv", "--stat=100,70,40", current, incoming, "--")
		if err != nil {
			return GitUpdate{}, err
		}
	}
	return review, nil
}

func PrepareGitDeployment(ctx context.Context, id string, serviceIDs []string, branch, remote string, revision int64) (GitUpdate, error) {
	token, err := AcquireProjectAdmission(id, "git review")
	if err != nil {
		return GitUpdate{}, err
	}
	defer token.Release()
	p, err := SnapshotProject(id)
	if err != nil {
		return GitUpdate{}, err
	}
	if p.ConfigRevision != revision {
		return GitUpdate{}, fmt.Errorf("settings changed; reload before reviewing")
	}
	if len(serviceIDs) == 0 || len(serviceIDs) > len(p.Config.Services) {
		return GitUpdate{}, fmt.Errorf("select one or more local services")
	}
	var top string
	selected := make(map[string]bool, len(serviceIDs))
	for _, id := range serviceIDs {
		if selected[id] {
			return GitUpdate{}, fmt.Errorf("duplicate service selection")
		}
		selected[id] = true
		var service *ServiceConfig
		for i := range p.Config.Services {
			if p.Config.Services[i].ServiceID == id {
				service = &p.Config.Services[i]
				break
			}
		}
		if service == nil {
			return GitUpdate{}, fmt.Errorf("selected service no longer exists")
		}
		if err := authorizeServiceRoot(p.Config, *service); err != nil {
			return GitUpdate{}, err
		}
		value, err := gitOutput(ctx, service.RootDir, "rev-parse", "--show-toplevel")
		if err != nil {
			return GitUpdate{}, err
		}
		root, err := filepath.EvalSymlinks(filepath.FromSlash(value))
		if err != nil {
			return GitUpdate{}, err
		}
		if !authorizedRootContains(p.Config.AuthorizedRoots, root) && !pathEqualOrWithin(p.Config.Run.ProjectPath, root) {
			return GitUpdate{}, fmt.Errorf("repository root is outside authorized workspace")
		}
		if top != "" && root != top {
			return GitUpdate{}, fmt.Errorf("deploy separately for services from different repositories")
		}
		top = root
	}
	review, err := prepareGitUpdate(ctx, top, branch, remote)
	if err != nil {
		return GitUpdate{}, err
	}
	review.ReviewID, review.ProjectID, review.ConfigRevision = uuid.NewString(), id, revision
	// Store the backend-first order regardless of checkbox click order.
	for _, role := range []ServiceRole{ServiceRoleBackend, ServiceRoleWeb, ServiceRoleFrontend} {
		for _, service := range p.Config.Services {
			if service.Role == role && selected[service.ServiceID] {
				review.ServiceIDs = append(review.ServiceIDs, service.ServiceID)
				if args := gitDependencyArgs(service); len(args) > 0 {
					manager := "npm"
					if service.Runtime == ServiceRuntimeBun {
						manager = "bun"
					}
					review.DependencyInstalls = append(review.DependencyInstalls, service.ServiceID+": "+manager+" "+strings.Join(args, " "))
				}
			}
		}
	}
	gitReviews.Lock()
	defer gitReviews.Unlock()
	for key, previous := range gitReviews.byID {
		if previous.ProjectID == id {
			delete(gitReviews.byID, key)
		}
	}
	if len(gitReviews.byID) >= 100 {
		return GitUpdate{}, fmt.Errorf("too many pending Git reviews")
	}
	gitReviews.byID[review.ReviewID] = review
	return review, nil
}

func ApplyGitDeployment(ctx context.Context, reviewID string, cb ApplicationCallbacks) (result error) {
	gitReviews.Lock()
	review, ok := gitReviews.byID[reviewID]
	delete(gitReviews.byID, reviewID)
	gitReviews.Unlock()
	if !ok {
		return fmt.Errorf("Git review expired; check updates again")
	}
	token, err := AcquireProjectAdmission(review.ProjectID, "git deployment")
	if err != nil {
		return err
	}
	defer token.Release()
	p, err := SnapshotProject(review.ProjectID)
	if err == nil && p.ConfigRevision != review.ConfigRevision {
		err = fmt.Errorf("project settings changed since review")
	}
	if err != nil {
		return err
	}
	defer func() {
		status := "succeeded"
		if result != nil {
			status = "failed"
		}
		_ = core.RecordActivity("deployments", core.Activity{ProjectID: review.ProjectID, OperationID: review.ReviewID, Kind: "git", Status: status})
	}()
	// Fetch happened during review. Advance the shared checkout once, then
	// deploy only the selected services in dependency order.
	if err := applyGitUpdate(ctx, review); err != nil {
		return err
	}
	installed := make(map[string]bool, len(review.DependencyInstalls))
	for _, id := range review.ServiceIDs {
		if err := deployGitService(ctx, review, id, cb, installed, token); err != nil {
			return fmt.Errorf("checkout at %s; deployment of %s failed: %w", review.Incoming, id, err)
		}
	}
	return nil
}

func deployGitService(ctx context.Context, review GitUpdate, id string, cb ApplicationCallbacks, installed map[string]bool, token *ProjectAdmissionToken) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p, err := SnapshotProject(review.ProjectID)
	if err != nil {
		return err
	}
	if p.ConfigRevision != review.ConfigRevision {
		return fmt.Errorf("settings changed since review")
	}
	for _, service := range p.Config.Services {
		if service.ServiceID != id {
			continue
		}
		registry.mu.RLock()
		current := registry.projects[review.ProjectID]
		var run *managedService
		if current != nil && current.RunID == p.RunID {
			run = current.serviceRuns[id]
		}
		active := run != nil && run.status == "running" && !run.stopping
		retry := run != nil && !run.stopping && run.status == "failed"
		registry.mu.RUnlock()
		if service.PreviewKind != PreviewKindStatic && active {
			if err := stopServiceAdmitted(review.ProjectID, id); err != nil {
				return err
			}
		}
		if args := gitDependencyArgs(service); len(args) != 0 {
			if err := authorizeServiceRoot(p.Config, service); err != nil {
				return err
			}
			key := service.RootDir + "\x00" + string(service.Runtime)
			if service.RuntimeSelection != nil {
				key += "\x00" + service.RuntimeSelection.CatalogID
			}
			if !installed[key] {
				if err := installGitDependencies(ctx, review, service, args); err != nil {
					return err
				}
				installed[key] = true
			}
		}
		if service.PreviewKind != "" {
			op, err := BuildService(review.ProjectID, id, review.ConfigRevision)
			if err != nil {
				return err
			}
			if err := WaitForProjectOperation(ctx, op.ID); err != nil {
				return err
			}
			_, err = startPreviewAdmitted(ctx, review.ProjectID, id, review.ConfigRevision, cb.ConfirmHostWarning, false, token)
			return err
		}
		if active || retry {
			if err := checkHostAllocation("", nil, cb.ConfirmHostWarning); err != nil {
				return err
			}
			return startServiceAdmitted(review.ProjectID, id, review.ConfigRevision, cb, ctx, nil)
		}
		return nil
	}
	return fmt.Errorf("selected service no longer exists")
}

func gitDependencyArgs(service ServiceConfig) []string {
	if service.Recipe == nil || service.Recipe.ID != "node-package" {
		return nil
	}
	if service.Runtime == ServiceRuntimeBun {
		return []string{"install", "--frozen-lockfile", "--ignore-scripts"}
	}
	return []string{"ci", "--ignore-scripts", "--no-audit", "--no-fund"}
}

func installGitDependencies(ctx context.Context, review GitUpdate, service ServiceConfig, args []string) error {
	lockfiles := []string{"package-lock.json", "npm-shrinkwrap.json"}
	if service.Runtime == ServiceRuntimeBun {
		lockfiles = []string{"bun.lock", "bun.lockb"}
	}
	for _, file := range lockfiles {
		info, err := os.Lstat(filepath.Join(service.RootDir, file))
		if err == nil && info.Mode().IsRegular() {
			resolution, err := ResolveServiceRuntime(ctx, service)
			if err != nil {
				return err
			}
			if resolution.Lease != nil {
				defer resolution.Lease.Release()
			}
			executable, argv, err := packageRuntimeCommand(resolution, args)
			if err != nil {
				return err
			}
			command := process.CommandConfig{Executable: executable, Args: argv, WorkDir: service.RootDir, MemoryMB: service.MemoryMB, CPUCores: service.CPUCores, TimeoutSeconds: 180}
			if err := runFiniteBuild(ctx, command, func(event string, data any) {
				if event == "build-log" {
					appendBuildLog(review.ProjectID, service.ServiceID, review.ReviewID, data.(map[string]interface{})["line"].(string))
				}
			}); err != nil {
				return fmt.Errorf("dependency install failed; check the service logs: %w", err)
			}
			return nil
		}
		if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("inspect dependency lockfile: %w", err)
		}
	}
	return fmt.Errorf("a regular package lockfile is required before installing dependencies")
}

func applyGitUpdate(ctx context.Context, reviewed GitUpdate) error {
	if !gitRevision.MatchString(reviewed.Current) || !gitRevision.MatchString(reviewed.Incoming) {
		return fmt.Errorf("invalid reviewed git revisions")
	}
	current, err := gitCheckout(ctx, reviewed.Root, reviewed.Branch)
	if err != nil {
		return err
	}
	if current != reviewed.Current {
		return fmt.Errorf("checkout changed since review")
	}
	if current == reviewed.Incoming {
		return nil // Retry deployment without mutating the checkout.
	}
	if _, err := gitOutput(ctx, reviewed.Root, "merge-base", "--is-ancestor", current, reviewed.Incoming); err != nil {
		return fmt.Errorf("incoming commit is not a fast-forward")
	}
	_, err = gitOutput(ctx, reviewed.Root, "merge", "--ff-only", "--no-edit", "--no-overwrite-ignore", reviewed.Incoming)
	return err
}
