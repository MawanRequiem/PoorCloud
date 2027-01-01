import { fireEvent, render, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { projects } from "../../wailsjs/go/models";
import type { ProjectState } from "../types";
import { LangProvider } from "../i18n";
import { ComposeLinks, type ComposeLinksProps } from "./ComposeLinks";

const daemon = "desktop-linux";
const projectID = "project-alpha";
const memberID = (n: number) => n.toString(16).padStart(64, "0");
const makeStack = (ids: string[]) => projects.DockerObject.createFrom({
  id: "compose-app", name: "compose-app", kind: "compose", daemon, status: "stopped",
  linkedProjects: 0, owned: false, memberIDs: ids,
});
const makeMember = (id: string, overrides: Partial<projects.DockerObject> = {}) => projects.DockerObject.createFrom({
  id, name: `member-${id.slice(-2)}`, kind: "container", daemon, status: "running",
  linkedProjects: 0, owned: false, ...overrides,
});
const makeProject = (dockerLinks: projects.DockerLink[] = []): ProjectState => ({
  projectID, revision: 1, configRevision: 1, name: "Project Alpha", version: "1",
  framework: "", port: 0, tunnelURL: "", tunnelStatus: "", status: "", processStatus: "",
  healthStatus: "", publishingStatus: "", limitsStatus: "", frontendStatus: "", ramMB: 0,
  cpuPercent: 0, memoryLimitMB: 0, runtime: "", scriptName: "", projectPath: "",
  devCommand: "", hasNode: false, hasBun: false,
  config: projects.ProjectConfig.createFrom({ dockerLinks }),
});
const link = (containerID: string, daemonName = daemon, startWithProject = false) =>
  projects.DockerLink.createFrom({ containerID, daemon: daemonName, startWithProject });
const renderLinks = (stack: projects.DockerObject, project = makeProject(), members = new Map<string, projects.DockerObject>()) => {
  const onApprove: ComposeLinksProps["onApprove"] = vi.fn().mockResolvedValue(undefined);
  const view = render(<LangProvider><ComposeLinks stack={stack} project={project} members={members} busy={false} onApprove={onApprove} /></LangProvider>);
  return { ...view, onApprove };
};
const membersFor = (ids: string[], overrides: (id: string, i: number) => Partial<projects.DockerObject> = () => ({})) =>
  new Map(ids.map((id, i) => [id, makeMember(id, overrides(id, i))]));
const approveLink = async (onApprove: ComposeLinksProps["onApprove"], stack: projects.DockerObject, expectedProject = projectID) => {
  fireEvent.click(screen.getByRole("button", { name: "Link containers" }));
  fireEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Link containers" }));
  expect(onApprove).toHaveBeenCalledWith(expectedProject, stack, false);
  await screen.findByRole("button", { name: "Link containers" });
};

it("rejects capacity overflow including 31 links on another daemon and two new", () => {
  const ids = [memberID(1), memberID(2)];
  const project = makeProject(Array.from({ length: 31 }, (_, i) => link(`other-${i}`, "other-daemon")));
  const { onApprove } = renderLinks(makeStack(ids), project, membersFor(ids));
  expect(screen.queryByRole("button", { name: "Link containers" })).toBeNull();
  expect(onApprove).not.toHaveBeenCalled();
});

it("allows exactly 32 total links", async () => {
  const ids = [memberID(1), memberID(2)];
  const stack = makeStack(ids);
  const project = makeProject(Array.from({ length: 30 }, (_, i) => link(`existing-${i}`)));
  const { onApprove } = renderLinks(stack, project, membersFor(ids));
  await approveLink(onApprove, stack);
});

it("shows sorted IDs in a read-only textbox and restores focus on Escape with 32 members", () => {
  const ids = Array.from({ length: 32 }, (_, i) => memberID(32 - i));
  const stack = makeStack([...ids].sort());
  renderLinks(stack, makeProject(), membersFor(ids));
  const trigger = screen.getByRole("button", { name: "Link containers" });
  trigger.focus();
  fireEvent.click(trigger);
  const dialog = screen.getByRole("alertdialog");
  const textbox = within(dialog).getByRole("textbox", { name: "Container IDs" });
  expect((textbox as HTMLTextAreaElement).readOnly).toBe(true);
  expect((textbox as HTMLTextAreaElement).value).toBe([...ids].sort().join("\n"));
  fireEvent.keyDown(dialog, { key: "Escape" });
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(document.activeElement).toBe(trigger);
});

it("rejects a mismatched stack name", () => {
  const id = memberID(1);
  const stack = projects.DockerObject.createFrom({ ...makeStack([id]), name: "different-stack" });
  const { onApprove } = renderLinks(stack, makeProject(), membersFor([id]));
  expect(screen.queryByRole("button", { name: "Link containers" })).toBeNull();
  expect(onApprove).not.toHaveBeenCalled();
});

it("rejects unsorted and duplicate member lists", () => {
  for (const ids of [[memberID(2), memberID(1)], [memberID(1), memberID(1)]]) {
    const { unmount } = renderLinks(makeStack(ids), makeProject(), membersFor([...new Set(ids)]));
    expect(screen.queryByRole("button", { name: "Link containers" })).toBeNull();
    unmount();
  }
});

it("rejects duplicate linked project IDs and missing members", () => {
  const id = memberID(1);
  const stack = makeStack([id]);
  const duplicate = renderLinks(stack, makeProject(), membersFor([id], () => ({ linkedProjects: 2, linkedProjectIDs: ["other", "other"] })));
  expect(screen.queryByRole("button", { name: "Link containers" })).toBeNull();
  duplicate.unmount();
  const missing = renderLinks(stack);
  expect(screen.queryByRole("button", { name: "Link containers" })).toBeNull();
  expect(missing.onApprove).not.toHaveBeenCalled();
});

it("rejects when all members already opted into this project", () => {
  const ids = [memberID(1), memberID(2)];
  const project = makeProject(ids.map((id) => link(id, daemon, true)));
  const members = membersFor(ids, () => ({ linkedProjects: 1, linkedProjectIDs: [projectID] }));
  const { onApprove } = renderLinks(makeStack(ids), project, members);
  expect(screen.queryByRole("button", { name: "Start linked containers project" })).toBeNull();
  expect(onApprove).not.toHaveBeenCalled();
});

it("dismisses review when member ID or project changes", () => {
  const id = memberID(1);
  const stack = makeStack([id]);
  const firstApprove: ComposeLinksProps["onApprove"] = vi.fn().mockResolvedValue(undefined);
  const { rerender } = render(<LangProvider><ComposeLinks stack={stack} project={makeProject()} members={membersFor([id])} busy={false} onApprove={firstApprove} /></LangProvider>);
  fireEvent.click(screen.getByRole("button", { name: "Link containers" }));
  expect(screen.getByRole("alertdialog")).toBeTruthy();
  const changedID = memberID(2);
  const changedStack = makeStack([changedID]);
  const changedApprove: ComposeLinksProps["onApprove"] = vi.fn().mockResolvedValue(undefined);
  rerender(<LangProvider><ComposeLinks stack={changedStack} project={makeProject()} members={membersFor([changedID])} busy={false} onApprove={changedApprove} /></LangProvider>);
  expect(screen.queryByRole("alertdialog")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Link containers" }));
  rerender(<LangProvider><ComposeLinks stack={changedStack} project={{ ...makeProject(), projectID: "project-beta" }} members={membersFor([changedID])} busy={false} onApprove={changedApprove} /></LangProvider>);
  expect(screen.queryByRole("alertdialog")).toBeNull();
});

it("permits an unlinked member with omitted linkedProjectIDs", async () => {
  const id = memberID(1);
  const stack = makeStack([id]);
  const { onApprove } = renderLinks(stack, makeProject(), new Map([[id, makeMember(id)]]));
  approveLink(onApprove, stack);
});
