package main

import (
	"testing"

	"localcloud/engine/projects"
)

func TestDockerActionRequiresCurrentReview(t *testing.T) {
	app := NewApp()
	if _, err := app.StartDockerOperation("unreviewed"); err == nil {
		t.Fatal("accepted Docker operation without a review")
	}
	app.dockerActionReview = &projects.DockerActionReview{ID: "current"}
	if _, err := app.StartDockerOperation("previous"); err == nil {
		t.Fatal("accepted a stale Docker review")
	}
	if _, err := app.ReviewDockerCreate("container", "test"); err == nil {
		t.Fatal("unexpected resource kind accepted")
	}
	if _, err := app.StartDockerOperation("current"); err == nil {
		t.Fatal("failed review left previous authorization usable")
	}
	app.dockerActionReview = &projects.DockerActionReview{ID: "canceled"}
	app.DiscardDockerReview("canceled")
	if _, err := app.StartDockerOperation("canceled"); err == nil {
		t.Fatal("canceled review is still authorized")
	}
}
