import { beforeEach, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { PublicationControls } from "./PublicationControls";
import { CancelOperation, GetOperation, PublishApplicationOperation, StopPublishing } from "../../wailsjs/go/main/App";
import type { ProjectState } from "../types";
import { projects } from "../../wailsjs/go/models";

vi.mock("../../wailsjs/go/main/App", () => ({
  CancelOperation: vi.fn().mockResolvedValue(undefined), StopPublishing: vi.fn().mockResolvedValue(undefined),
  PublishApplicationOperation: vi.fn(), GetOperation: vi.fn(),
}));
const project = { projectID: "p1", configRevision: 7, processStatus: "stopped", config: { publishing: { mode: "named", target: "api" } } } as ProjectState;
beforeEach(() => { sessionStorage.clear(); vi.resetAllMocks(); });

it("publishes explicitly with the saved revision and retains the operation across remount", async () => {
  vi.mocked(PublishApplicationOperation).mockResolvedValue({ id: "op1" } as Awaited<ReturnType<typeof PublishApplicationOperation>>);
  vi.mocked(GetOperation).mockResolvedValue({ id: "op1", projectID: "p1", status: "running", phase: "public-readiness" } as Awaited<ReturnType<typeof GetOperation>>);
  const view = render(<PublicationControls project={project} />);
  expect(PublishApplicationOperation).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Publish API" }));
  await waitFor(() => expect(GetOperation).toHaveBeenCalledWith("op1"));
  expect(PublishApplicationOperation).toHaveBeenCalledWith("p1", 7);
  expect(screen.getByRole("status").textContent).toContain("Checking public");
  view.unmount();
  render(<PublicationControls project={project} />);
  fireEvent.click(screen.getByRole("button", { name: "Cancel publication" }));
  await waitFor(() => expect(CancelOperation).toHaveBeenCalledWith("op1"));
  expect(StopPublishing).not.toHaveBeenCalled();
});

it("stops only publication after readiness", async () => {
  render(<PublicationControls project={{ ...project, publishingStatus: "connected", processStatus: "running" }} />);
  fireEvent.click(screen.getByRole("button", { name: "Stop publishing" }));
  await waitFor(() => expect(StopPublishing).toHaveBeenCalledWith("p1"));
  expect(PublishApplicationOperation).not.toHaveBeenCalled();
});

it("shows rejection without inventing a successful publication", async () => {
  vi.mocked(PublishApplicationOperation).mockRejectedValue(new Error("settings changed"));
  render(<PublicationControls project={project} />);
  fireEvent.click(screen.getByRole("button", { name: "Publish API" }));
  await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("settings changed"));
  expect(sessionStorage.getItem("poorcloud.publication.p1")).toBeNull();
});

it("does not advertise publishing when disabled", () => {
  render(<PublicationControls project={{ ...project, config: projects.ProjectConfig.createFrom({ ...project.config, publishing: { mode: "off" } }) }} />);
  expect(screen.queryByRole("button")).toBeNull();
});
