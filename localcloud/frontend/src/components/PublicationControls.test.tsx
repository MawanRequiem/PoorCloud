import { beforeEach, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { PublicationControls } from "./PublicationControls";
import { CancelOperation, GetOperation, PublishApplicationOperation, StopPublishing } from "../../wailsjs/go/main/App";
import type { ProjectState } from "../types";
import { LangProvider, useLang } from "../i18n";
import { projects } from "../../wailsjs/go/models";

vi.mock("../../wailsjs/go/main/App", () => ({
  CancelOperation: vi.fn().mockResolvedValue(undefined), StopPublishing: vi.fn().mockResolvedValue(undefined),
  PublishApplicationOperation: vi.fn(), GetOperation: vi.fn(),
}));
const project = { projectID: "p1", configRevision: 7, processStatus: "stopped", config: { publishing: { mode: "named", target: "api" } } } as ProjectState;
beforeEach(() => { sessionStorage.clear(); vi.resetAllMocks(); });
const renderLocalized = (lang: "id" | "en", view: React.ReactNode) => {
  localStorage.setItem("lc-lang", lang);
  return render(<LangProvider>{view}</LangProvider>);
};

it("publishes explicitly with the saved revision and retains the operation across remount", async () => {
  vi.mocked(PublishApplicationOperation).mockResolvedValue({ id: "op1" } as Awaited<ReturnType<typeof PublishApplicationOperation>>);
  vi.mocked(GetOperation).mockResolvedValue({ id: "op1", projectID: "p1", status: "running", phase: "public-readiness" } as Awaited<ReturnType<typeof GetOperation>>);
  const view = renderLocalized("en", <PublicationControls project={project} />);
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
  renderLocalized("en", <PublicationControls project={{ ...project, config: projects.ProjectConfig.createFrom({ ...project.config, publishing: { mode: "off" } }) }} />);
  expect(screen.queryByRole("button")).toBeNull();
});

it("localizes visible and accessible publication targets when language changes", () => {
  function LanguageSwitch() {
    const { setLang } = useLang();
    return <button onClick={() => setLang("id")}>Indonesian</button>;
  }
  renderLocalized("en", <><LanguageSwitch /><PublicationControls project={project} /></>);
  expect(screen.getByRole("heading", { name: "Public API Named tunnel" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Publish API" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Indonesian" }));
  expect(screen.getByRole("heading", { name: "API Publik Tunnel bernama" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Publikasikan API" })).toBeTruthy();
  expect(localStorage.getItem("lc-lang")).toBe("id");
});

it("updates native failure copy on language change without changing the saved choice", async () => {
  vi.mocked(PublishApplicationOperation).mockRejectedValue(new Error("settings changed"));
  function LanguageSwitch() {
    const { setLang } = useLang();
    return <button onClick={() => setLang("id")}>Indonesian</button>;
  }
  renderLocalized("en", <><LanguageSwitch /><PublicationControls project={project} /></>);
  fireEvent.click(screen.getByRole("button", { name: "Indonesian" }));
  fireEvent.click(screen.getByRole("button", { name: "Publikasikan API" }));
  await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("Tindakan publikasi gagal: Error: settings changed"));
  expect(project.config?.publishing?.target).toBe("api");
  expect(sessionStorage.getItem("poorcloud.publication.p1")).toBeNull();
});
