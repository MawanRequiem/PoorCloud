package main

import (
	"localcloud/engine/projects"
)

// DockerComposeStackAction requires an explicit stack and start/stop action.
func (a *App) DockerComposeStackAction(object projects.DockerObject, action string) error {
	return projects.DockerComposeStackAction(a.appContext(), object, action)
}
