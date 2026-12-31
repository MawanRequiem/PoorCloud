package projects

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"time"
)

var dockerComposeLinkID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)

func (run dockerRunner) linkComposeMembers(ctx context.Context, projectID string, stack DockerObject, startup bool) error {
	if stack.Kind != "compose" || !dockerComposeLinkID.MatchString(stack.ID) || stack.Name != stack.ID || stack.Owned || stack.Daemon == "" || len(stack.Daemon) > 512 || len(stack.MemberIDs) == 0 || len(stack.MemberIDs) > 32 {
		return fmt.Errorf("invalid Compose link identity")
	}
	for i, id := range stack.MemberIDs {
		if !dockerFullID.MatchString(id) || i > 0 && stack.MemberIDs[i-1] >= id {
			return fmt.Errorf("invalid reviewed Compose member identities")
		}
	}

	dockerLinkMu.Lock()
	defer dockerLinkMu.Unlock()
	token, err := AcquireProjectAdmission(projectID, "Compose Docker link edit")
	if err != nil {
		return err
	}
	defer token.Release()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ids, discoveryErr := discoverDockerComposeMembersWithPolicy(ctx, stack, stack.Daemon, run, func(_, _, _, runID string) error {
		if runID != "" && runID != "<no value>" {
			return fmt.Errorf("Compose stack contains a PoorCloud-owned container")
		}
		return nil
	})
	if discoveryErr != nil || len(ids) == 0 || !slices.Equal(ids, stack.MemberIDs) {
		return fmt.Errorf("Compose membership changed; refresh inventory")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return changeProject(projectID, func(p *Project) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			if err := applyComposeMemberLink(p, stack, id, startup); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
}

func applyComposeMemberLink(p *Project, stack DockerObject, id string, startup bool) error {
	index := slices.IndexFunc(p.Config.DockerLinks, func(link DockerLink) bool {
		return link.Daemon == stack.Daemon && link.ContainerID == id
	})
	count, reserved := dockerLinkUsage(DockerObject{Daemon: stack.Daemon, ID: id})
	if startup {
		if index < 0 || count != 1 {
			return fmt.Errorf("startup policy requires an exclusively linked Docker container")
		}
		p.Config.DockerLinks[index].StartWithProject = true
		return nil
	}
	if index >= 0 {
		return nil
	}
	if reserved {
		return fmt.Errorf("startup policy must be disabled before sharing Docker link")
	}
	if len(p.Config.DockerLinks) >= 32 {
		return fmt.Errorf("project Docker link limit exceeded")
	}
	p.Config.DockerLinks = append(p.Config.DockerLinks, DockerLink{Daemon: stack.Daemon, ContainerID: id, Name: stack.Name})
	return nil
}
