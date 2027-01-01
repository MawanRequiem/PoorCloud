import type { ProjectState } from "../types";

export function indexDockerLinks(projects: readonly ProjectState[]) {
  const byDaemon = new Map<string, Map<string, Map<string, string>>>();
  let total = 0;
  let shared = 0;

  for (const project of projects) {
    const projectID = project.projectID;
    if (!projectID) continue;

    for (const link of project.config?.dockerLinks ?? []) {
      const { daemon, containerID } = link;
      if (!daemon || !containerID) continue;

      let byContainer = byDaemon.get(daemon);
      if (!byContainer) byDaemon.set(daemon, byContainer = new Map());
      let byProject = byContainer.get(containerID);
      if (!byProject) {
        byContainer.set(containerID, byProject = new Map());
        total++;
      }
      if (!byProject.has(projectID)) {
        if (byProject.size === 1) shared++;
        byProject.set(projectID, project.name);
      }
    }
  }

  return { byDaemon, total, shared };
}
