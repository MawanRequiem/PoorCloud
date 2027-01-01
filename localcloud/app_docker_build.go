package main

import (
	"errors"

	"localcloud/engine/operations"
	"localcloud/engine/projects"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// PickDockerBuild uses two native pickers, never renderer-supplied filesystem
// paths. Any new review invalidates the previous unconsumed authorization.
func (a *App) PickDockerBuild(image string) (*projects.DockerActionReview, error) {
	a.dockerActionMu.Lock()
	defer a.dockerActionMu.Unlock()
	a.dockerActionReview = nil
	a.hostDialogMu.Lock()
	defer a.hostDialogMu.Unlock()
	root, err := wailsRuntime.OpenDirectoryDialog(a.appContext(), wailsRuntime.OpenDialogOptions{Title: "Select Docker build context"})
	if err != nil || root == "" {
		return nil, err
	}
	file, err := wailsRuntime.OpenFileDialog(a.appContext(), wailsRuntime.OpenDialogOptions{Title: "Select Dockerfile within build context", DefaultDirectory: root, ShowHiddenFiles: true})
	if err != nil || file == "" {
		return nil, err
	}
	a.dockerActionReview, err = projects.ReviewDockerAction(a.appContext(), "build", image, root, file, "")
	return a.dockerActionReview, err
}

func (a *App) ReviewDockerTransfer(kind, image string) (*projects.DockerActionReview, error) {
	a.dockerActionMu.Lock()
	defer a.dockerActionMu.Unlock()
	a.dockerActionReview = nil
	if kind != "pull" && kind != "push" {
		return nil, errors.New("unknown Docker registry action")
	}
	review, err := projects.ReviewDockerAction(a.appContext(), kind, image, "", "", "")
	a.dockerActionReview = review
	return review, err
}

func (a *App) ReviewDockerCreate(kind, name string) (*projects.DockerActionReview, error) {
	a.dockerActionMu.Lock()
	defer a.dockerActionMu.Unlock()
	a.dockerActionReview = nil
	if kind != "volume" && kind != "network" {
		return nil, errors.New("unknown Docker resource kind")
	}
	review, err := projects.ReviewDockerAction(a.appContext(), kind, "", "", "", name)
	a.dockerActionReview = review
	return review, err
}

func (a *App) DiscardDockerReview(reviewID string) {
	a.dockerActionMu.Lock()
	defer a.dockerActionMu.Unlock()
	if a.dockerActionReview != nil && a.dockerActionReview.ID == reviewID {
		a.dockerActionReview = nil
	}
}

func (a *App) StartDockerOperation(reviewID string) (*operations.OperationState, error) {
	a.dockerActionMu.Lock()
	defer a.dockerActionMu.Unlock()
	review := a.dockerActionReview
	if review == nil || review.ID != reviewID {
		return nil, errors.New("review this Docker action before confirming it")
	}
	a.dockerActionReview = nil
	state, err := projects.StartDockerActionOperation(*review)
	return &state, err
}

func (a *App) DockerResourceAction(object projects.DockerObject, action string) error {
	return projects.DockerResourceAction(a.appContext(), object, action)
}
