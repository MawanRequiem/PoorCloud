import { beforeEach, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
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

it("shows Indonesian polling failure and does not retry the failed operation", async () => {
  vi.mocked(PublishApplicationOperation).mockResolvedValue({ id: "op-poll-fail" } as Awaited<ReturnType<typeof PublishApplicationOperation>>);
  vi.mocked(GetOperation).mockRejectedValue(new Error("poll unavailable"));

  renderLocalized("id", <PublicationControls project={project} />);
  fireEvent.click(screen.getByRole("button", { name: "Publikasikan API" }));

  await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("Gagal memeriksa status publikasi: Error: poll unavailable"));
  expect(PublishApplicationOperation).toHaveBeenCalledTimes(1);
  expect(GetOperation).toHaveBeenCalledTimes(1);
  expect(StopPublishing).not.toHaveBeenCalled();
});

it("shows Indonesian stop failure without issuing duplicate stop actions", async () => {
  vi.mocked(StopPublishing).mockRejectedValue(new Error("stop unavailable"));

  renderLocalized("id", <PublicationControls project={{ ...project, publishingStatus: "connected", processStatus: "running" }} />);
  fireEvent.click(screen.getByRole("button", { name: "Hentikan publikasi" }));

  await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("Tindakan publikasi gagal: Error: stop unavailable"));
  expect(StopPublishing).toHaveBeenCalledTimes(1);
  expect(StopPublishing).toHaveBeenCalledWith("p1");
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

it("localizes publication headings, cancellation labels, and status variants", async () => {
  for (const [lang, heading, publish, cancel, stopping, checking] of [
    ["en", "Public API Named tunnel", "Publish API", "Cancel publication", "Starting required services…", "Checking public reachability…"],
    ["id", "API Publik Tunnel bernama", "Publikasikan API", "Batalkan publikasi", "Memulai layanan yang diperlukan…", "Memeriksa akses publik…"],
  ] as const) {
    sessionStorage.clear();
    localStorage.clear();
    vi.mocked(PublishApplicationOperation).mockResolvedValue({ id: "op1" } as Awaited<ReturnType<typeof PublishApplicationOperation>>);
    vi.mocked(GetOperation).mockResolvedValue({ id: "op1", projectID: "p1", status: "running", phase: "starting" } as Awaited<ReturnType<typeof GetOperation>>);
    const view = renderLocalized(lang, <PublicationControls project={project} />);
    const first = within(view.container);
    expect(first.getByRole("heading", { name: heading })).toBeTruthy();
    fireEvent.click(first.getByRole("button", { name: publish }));
    await waitFor(() => expect(first.getByRole("status").textContent).toContain(stopping));
    fireEvent.click(first.getByRole("button", { name: cancel }));
    view.unmount();

    vi.mocked(GetOperation).mockResolvedValue({ id: "op1", projectID: "p1", status: "running", phase: "public-readiness" } as Awaited<ReturnType<typeof GetOperation>>);
    const checkingView = renderLocalized(lang, <PublicationControls project={project} />);
    const checkingRender = within(checkingView.container);
    await waitFor(() => expect(checkingRender.getByRole("status").textContent).toContain(checking));
    fireEvent.click(checkingRender.getByRole("button", { name: cancel }));
    await waitFor(() => expect(CancelOperation).toHaveBeenCalled());
    checkingView.unmount();
  }
});

it("uses the current language for deferred publication progress and completion", async () => {
  vi.mocked(PublishApplicationOperation).mockResolvedValue({ id: "op1" } as Awaited<ReturnType<typeof PublishApplicationOperation>>);
  const deferredStatus = Promise.withResolvers<Awaited<ReturnType<typeof GetOperation>>>();
  const resolveStatus = deferredStatus.resolve;
  vi.mocked(GetOperation).mockImplementationOnce(() => deferredStatus.promise);
  vi.mocked(GetOperation).mockResolvedValue({ id: "op1", projectID: "p1", status: "succeeded" } as Awaited<ReturnType<typeof GetOperation>>);
  function LanguageSwitch() {
    const { setLang } = useLang();
    return <button onClick={() => setLang("id")}>Indonesian</button>;
  }
  renderLocalized("en", <><LanguageSwitch /><PublicationControls project={project} /></>);
  fireEvent.click(screen.getByRole("button", { name: "Publish API" }));
  await waitFor(() => expect(GetOperation).toHaveBeenCalledTimes(1));
  fireEvent.click(screen.getByRole("button", { name: "Indonesian" }));
  vi.useFakeTimers();
  try {
    await act(async () => {
      resolveStatus({ id: "op1", projectID: "p1", status: "running", phase: "starting" } as Awaited<ReturnType<typeof GetOperation>>);
      await deferredStatus.promise;
    });
    expect(screen.getByRole("status").textContent).toContain("Memulai layanan yang diperlukan…");
    await act(async () => { await vi.advanceTimersByTimeAsync(500); });
    expect(screen.getByRole("status").textContent).toContain("Publikasi siap.");
    expect(GetOperation).toHaveBeenCalledTimes(2);
  } finally {
    vi.useRealTimers();
  }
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
