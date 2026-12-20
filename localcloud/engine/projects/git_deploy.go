package projects

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/google/uuid"
	"time"
)

type GitUpdate struct {
	ReviewID       string `json:"reviewID"`
	ProjectID      string `json:"projectID"`
	ServiceID      string `json:"serviceID"`
	ConfigRevision int64  `json:"configRevision"`
	Root           string `json:"root"`
	Branch         string `json:"branch"`
	Remote         string `json:"remote"`
	Current        string `json:"current"`
	Incoming       string `json:"incoming"`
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
	return GitUpdate{Root: top, Branch: branch, Remote: remote, Current: current, Incoming: incoming}, nil
}

func PrepareGitDeployment(ctx context.Context, id, serviceID, branch, remote string, revision int64) (GitUpdate, error) {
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
	var service *ServiceConfig
	for i := range p.Config.Services {
		if p.Config.Services[i].ServiceID == serviceID {
			service = &p.Config.Services[i]
			break
		}
	}
	if service == nil {
		return GitUpdate{}, fmt.Errorf("select local service")
	}
	if err := authorizeServiceRoot(p.Config, *service); err != nil {
		return GitUpdate{}, err
	}
	top, err := gitOutput(ctx, service.RootDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return GitUpdate{}, err
	}
	top = filepath.Clean(filepath.FromSlash(top))
	if !authorizedRootContains(p.Config.AuthorizedRoots, top) && !pathEqualOrWithin(p.Config.Run.ProjectPath, top) {
		return GitUpdate{}, fmt.Errorf("repository root is outside authorized workspace")
	}
	review, err := prepareGitUpdate(ctx, top, branch, remote)
	if err != nil {
		return GitUpdate{}, err
	}
	review.ReviewID, review.ProjectID, review.ServiceID, review.ConfigRevision = uuid.NewString(), id, serviceID, revision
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

func ApplyGitDeployment(ctx context.Context, reviewID string, cb ApplicationCallbacks) error {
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
	p, err := SnapshotProject(review.ProjectID)
	if err == nil && p.ConfigRevision != review.ConfigRevision {
		err = fmt.Errorf("project settings changed since review")
	}
	if err != nil {
		token.Release()
		return err
	}
	var selected *ServiceConfig
	for i := range p.Config.Services {
		if p.Config.Services[i].ServiceID == review.ServiceID {
			selected = &p.Config.Services[i]
			break
		}
	}
	if selected == nil {
		token.Release()
		return fmt.Errorf("reviewed service was removed")
	}
	if review.Current == review.Incoming {
		token.Release()
		return nil
	}
	// Source checkout is updated once. Only the selected service is deployed.
	// Development watchers of sibling services may see shared source changes.
	if err = applyGitUpdate(ctx, review); err != nil {
		token.Release()
		return err
	}
	active := false
	for _, state := range ListProjects() {
		if state.ProjectID == review.ProjectID {
			for _, service := range state.Services {
				if service.ServiceID == review.ServiceID && service.Status == "running" {
					active = true
				}
			}
		}
	}
	if selected.PreviewKind != "static" && active {
		err = stopServiceAdmitted(review.ProjectID, review.ServiceID)
	}
	token.Release()
	if err != nil {
		return err
	}
	if selected.PreviewKind != "" {
		op, err := BuildService(review.ProjectID, review.ServiceID, review.ConfigRevision)
		if err != nil {
			return err
		}
		if err = WaitForProjectOperation(ctx, op.ID); err != nil {
			return err
		}
		_, err = StartPreview(review.ProjectID, review.ServiceID, review.ConfigRevision, cb.ConfirmHostWarning)
		return err
	}
	if active {
		return StartService(review.ProjectID, review.ServiceID, cb)
	}
	return nil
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
	if _, err := gitOutput(ctx, reviewed.Root, "merge-base", "--is-ancestor", current, reviewed.Incoming); err != nil {
		return fmt.Errorf("incoming commit is not a fast-forward")
	}
	_, err = gitOutput(ctx, reviewed.Root, "merge", "--ff-only", "--no-edit", reviewed.Incoming)
	return err
}
