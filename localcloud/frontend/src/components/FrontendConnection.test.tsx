import { beforeEach, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { FrontendConnection } from "./FrontendConnection";
import { LangProvider } from "../i18n";
import type { ProjectState } from "../types";
import { core, vercel } from "../../wailsjs/go/models";
import { ConnectFrontend, ConnectProvider, DeployFrontend, DisconnectFrontend, GetProject, ListConnections, PrepareVercelDeployment, PrepareVercelStaticDeployment, RecoverFrontendDeployment, SyncFrontendDeployment } from "../../wailsjs/go/main/App";
import { EventsOn } from "../../wailsjs/runtime/runtime";

vi.mock("../../wailsjs/go/main/App", () => ({
  ConnectFrontend: vi.fn(), DeployFrontend: vi.fn(), ListConnections: vi.fn(),
  PrepareVercelDeployment: vi.fn(), PrepareVercelStaticDeployment: vi.fn(), SyncFrontendDeployment: vi.fn(),
  ConnectProvider: vi.fn(), DisconnectFrontend: vi.fn(), GetProject: vi.fn(), RecoverFrontendDeployment: vi.fn(),
}));
vi.mock("../../wailsjs/runtime/runtime", () => ({ EventsOn: vi.fn(() => () => {}) }));

const project = {
  projectID: "local-1", name: "Store", configRevision: 8,
  healthStatus: "healthy", tunnelStatus: "CONNECTED", publishingStatus: "connected",
  tunnelURL: "https://api.trycloudflare.com", backendEndpointURL: "https://api.trycloudflare.com",
  config: { publishing: { mode: "temporary" }, frontend: { connectionID: "v", projectID: "prj_1", target: "preview", branch: "feature/cart", envKey: "VITE_API_URL", requestMode: "browser", autoSync: false } },
} as ProjectState;
const prep = vercel.DeploymentPreparation.createFrom({ preparationID: "review-1", projectID: "local-1", projectRevision: 8, deliveryMode: "git", providerProjectId: "prj_1", providerProjectName: "store-web", providerTeamId: "team_1", target: "preview", branch: "feature/cart", gitSourceSummary: "github.com/acme/store · feature/cart", publicEndpoint: "https://api.trycloudflare.com", envChanges: [{key:"VITE_API_URL",target:"preview",gitBranch:"feature/cart",action:"update"}], expiresAt: "2026-12-28T12:00:00Z" });
const view = (value = project) => render(<LangProvider><FrontendConnection project={value} onClose={vi.fn()} onUpdated={vi.fn()} /></LangProvider>);
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(ListConnections).mockResolvedValue([core.ProviderConnection.createFrom({provider:"vercel",connectionID:"v"})]);
  vi.mocked(EventsOn).mockReturnValue(() => {});
});

it("reviews the saved preview plan and deploys only the exact approved preparation", async () => {
  vi.mocked(PrepareVercelDeployment).mockResolvedValue(prep);
  vi.mocked(DeployFrontend).mockResolvedValue(vercel.SyncResult.createFrom({deploymentID:"d1",deploymentURL:"store.vercel.app",status:"BUILDING"}));
  view();
  await screen.findByRole("option", {name:"v"});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  await waitFor(() => expect(PrepareVercelDeployment).toHaveBeenCalledWith("local-1", 8));
  expect(screen.getByText("preview · feature/cart")).toBeTruthy();
  expect(screen.getAllByText("https://api.trycloudflare.com")).toHaveLength(2);
  expect(screen.getByText(/VITE_API_URL/)).toBeTruthy();
  expect(DeployFrontend).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", {name:/approve and deploy/i}));
  await waitFor(() => expect(DeployFrontend).toHaveBeenCalledWith("local-1", "review-1"));
  expect(SyncFrontendDeployment).not.toHaveBeenCalled();
});

it("prepares against the refreshed revision after saving a changed frontend link", async () => {
  const changed = {...project, config:{...project.config, frontend:{...project.config?.frontend, projectID:"prj_new"}}} as ProjectState;
  const refreshed = {...changed, configRevision:9} as ProjectState;
  vi.mocked(ConnectFrontend).mockResolvedValue(undefined as never);
  vi.mocked(GetProject).mockResolvedValue(refreshed as never);
  vi.mocked(PrepareVercelDeployment).mockResolvedValue(vercel.DeploymentPreparation.createFrom({...prep, projectRevision:9, providerProjectId:"prj_new"}));
  view();
  await screen.findByRole("option", {name:"v"});
  fireEvent.change(screen.getByLabelText(/Vercel Project ID/), {target:{value:"prj_new"}});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  await waitFor(() => expect(PrepareVercelDeployment).toHaveBeenCalledWith("local-1", 9));
  expect(GetProject).toHaveBeenCalledWith("local-1");
  expect(ConnectFrontend).toHaveBeenCalledOnce();
});

it("blocks review when refreshing the saved link fails", async () => {
  vi.mocked(ConnectFrontend).mockResolvedValue(undefined as never);
  vi.mocked(GetProject).mockRejectedValue(new Error("refresh unavailable"));
  view();
  await screen.findByRole("option", {name:"v"});
  fireEvent.change(screen.getByLabelText(/Vercel Project ID/), {target:{value:"prj_new"}});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  expect((await screen.findByRole("alert")).textContent).toMatch(/refresh unavailable/);
  expect(PrepareVercelDeployment).not.toHaveBeenCalled();
});

it("does not offer approval for an incompatible preparation", async () => {
  vi.mocked(PrepareVercelDeployment).mockResolvedValue(vercel.DeploymentPreparation.createFrom({...prep, incompatibilities:["unsupported project"]}));
  view();
  await screen.findByRole("option", {name:"v"});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  expect((await screen.findByRole("alert")).textContent).toMatch(/unsupported project/);
  expect(screen.queryByRole("button", {name:/approve and deploy/i})).toBeNull();
  expect(DeployFrontend).not.toHaveBeenCalled();
});

it("locks approval after an unknown event until reconciliation", async () => {
  const unknownProject = {...project, deployment:{operationID:"op-1"}} as ProjectState;
  vi.mocked(PrepareVercelDeployment).mockResolvedValue(prep);
  vi.mocked(RecoverFrontendDeployment).mockResolvedValue({status:"failed"} as never);
  view(unknownProject);
  await screen.findByRole("option", {name:"v"});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  await screen.findByRole("button", {name:/approve and deploy/i});
  const handler = vi.mocked(EventsOn).mock.calls.find(([event]) => event === "frontend-status")?.[1] as ((data: unknown) => void) | undefined;
  act(() => handler?.({projectID:"local-1", status:"unknown", error:"reconcile required"}));
  await waitFor(() => expect(screen.queryByRole("button", {name:/approve and deploy/i})).toBeNull());
  fireEvent.click(screen.getByRole("button", {name:/reconcile deployment status/i}));
  await waitFor(() => expect(RecoverFrontendDeployment).toHaveBeenCalledWith("local-1", "op-1"));
});

it("blocks review if the refreshed saved link differs from the approved inputs", async () => {
  vi.mocked(ConnectFrontend).mockResolvedValue(undefined as never);
  vi.mocked(GetProject).mockResolvedValue({...project, configRevision:9, config:{...project.config, frontend:{...project.config?.frontend, projectID:"prj_other"}}} as never);
  view();
  await screen.findByRole("option", {name:"v"});
  fireEvent.change(screen.getByLabelText(/Vercel Project ID/), {target:{value:"prj_new"}});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  expect((await screen.findByRole("alert")).textContent).toMatch(/changed during review/i);
  expect(PrepareVercelDeployment).not.toHaveBeenCalled();
});

it("keeps an unknown deployment outcome out of automatic retries", async () => {
  vi.mocked(PrepareVercelDeployment).mockResolvedValue(prep);
  vi.mocked(DeployFrontend).mockRejectedValue(new Error("deployment outcome unknown; reconcile before retry"));
  view();
  await screen.findByRole("option", {name:"v"});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  await screen.findByRole("button", {name:/approve and deploy/i});
  fireEvent.click(screen.getByRole("button", {name:/approve and deploy/i}));
  expect((await screen.findByRole("alert")).textContent).toMatch(/reconcile before retry/);
  expect(screen.queryByRole("button", {name:/approve and deploy/i})).toBeNull();
  expect(DeployFrontend).toHaveBeenCalledTimes(1);
});

it("cancels a deployment review without deploying", async () => {
  vi.mocked(PrepareVercelDeployment).mockResolvedValue(prep);
  view();
  await screen.findByRole("option", {name:"v"});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  await screen.findByRole("button", {name:/approve and deploy/i});
  fireEvent.click(screen.getByRole("button", {name:/cancel review/i}));
  expect(screen.queryByRole("region", {name:"Deployment review"})).toBeNull();
  expect(DeployFrontend).not.toHaveBeenCalled();
});

it("invalidates a reviewed preparation when auto-deploy consent changes", async () => {
  vi.mocked(PrepareVercelDeployment).mockResolvedValue(prep);
  view();
  await screen.findByRole("option", {name:"v"});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  await screen.findByRole("button", {name:/approve and deploy/i});
  fireEvent.click(screen.getByRole("checkbox"));
  expect(screen.queryByRole("button", {name:/approve and deploy/i})).toBeNull();
});

it.each([
  ["team", () => fireEvent.change(screen.getByLabelText(/Team ID/), {target:{value:"team_new"}})],
  ["consent", () => fireEvent.click(screen.getByRole("checkbox"))],
  ["target", () => fireEvent.change(screen.getByLabelText(/Target Environment/), {target:{value:"production"}})],
  ["branch", () => fireEvent.change(screen.getByLabelText(/Preview Git branch/), {target:{value:"release"}})],
  ["connection", () => fireEvent.change(screen.getByLabelText(/Vercel Connection/), {target:{value:"__new__"}})],
  ["environment key", () => fireEvent.change(screen.getByLabelText(/Environment Variable Name/), {target:{value:"API_ENDPOINT"}})],
])("does not restore approval after %s changes during preparation", async (_change, changeInputs) => {
  const { promise, resolve } = Promise.withResolvers<vercel.DeploymentPreparation>();
  vi.mocked(PrepareVercelDeployment).mockReturnValue(promise);
  view();
  await screen.findByRole("option", {name:"v"});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  expect(PrepareVercelDeployment).toHaveBeenCalledWith("local-1", 8);
  changeInputs();
  await act(async () => resolve(prep));
  expect(screen.queryByRole("button", {name:/approve and deploy/i})).toBeNull();
  expect(DeployFrontend).not.toHaveBeenCalled();
});

it.each([
  ["project ID", /Vercel Project ID/, ""],
  ["environment key", /Environment Variable Name/, ""],
  ["connection", /Vercel Connection/, ""],
  ["preview branch", /Preview Git branch/, ""],
])("blocks review when required %s is missing", async (_field, label, value) => {
  view();
  await screen.findByRole("option", {name:"v"});
  fireEvent.change(screen.getByLabelText(label), {target:{value}});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  expect((await screen.findByRole("alert")).textContent).toMatch(/required|choose the git branch/i);
  expect(PrepareVercelDeployment).not.toHaveBeenCalled();
});

it("disables review without a healthy public endpoint", async () => {
  view({...project, healthStatus:"unhealthy"} as ProjectState);
  await screen.findByRole("option", {name:"v"});
  expect(screen.getByRole("button", {name:/review deployment/i}).hasAttribute("disabled")).toBe(true);
  expect(PrepareVercelDeployment).not.toHaveBeenCalled();
});

it("requires a token before creating a new Vercel connection", async () => {
  view();
  await screen.findByRole("option", {name:"v"});
  fireEvent.change(screen.getByLabelText(/Vercel Connection/), {target:{value:"__new__"}});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  expect((await screen.findByRole("alert")).textContent).toMatch(/Vercel API Token is required/i);
  expect(ConnectProvider).not.toHaveBeenCalled();
  expect(PrepareVercelDeployment).not.toHaveBeenCalled();
});

it("creates a new connection with the entered token before preparing", async () => {
  vi.mocked(ConnectProvider).mockResolvedValue(core.ProviderConnection.createFrom({provider:"vercel",connectionID:"v-new"}));
  const refreshed = {...project, configRevision:9, config:{...project.config, frontend:{...project.config?.frontend, connectionID:"v-new"}}} as ProjectState;
  vi.mocked(GetProject).mockResolvedValue(refreshed as never);
  vi.mocked(PrepareVercelDeployment).mockResolvedValue(vercel.DeploymentPreparation.createFrom({...prep, projectRevision:9}));
  view();
  await screen.findByRole("option", {name:"v"});
  fireEvent.change(screen.getByLabelText(/Vercel Connection/), {target:{value:"__new__"}});
  fireEvent.change(screen.getByLabelText(/Vercel API Token/), {target:{value:"  secret-token  "}});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  await waitFor(() => expect(ConnectProvider).toHaveBeenCalledWith("vercel", "secret-token", "secure"));
  await waitFor(() => expect(PrepareVercelDeployment).toHaveBeenCalledWith("local-1", 9));
  expect(GetProject).toHaveBeenCalledWith("local-1");
  expect(screen.queryByLabelText(/Vercel API Token/)).toBeNull();
  expect(screen.queryByDisplayValue(/secret-token/)).toBeNull();
});

it("shows deployment ready when the matching readiness event arrives", async () => {
  const onUpdated = vi.fn();
  render(<LangProvider><FrontendConnection project={project} onClose={vi.fn()} onUpdated={onUpdated} /></LangProvider>);
  await screen.findByRole("option", {name:"v"});
  const handler = vi.mocked(EventsOn).mock.calls.find(([event]) => event === "frontend-status")?.[1] as ((data: unknown) => void) | undefined;
  act(() => handler?.({projectID:"local-1", status:"syncing", readyState:"READY", deploymentID:"d-ready", deploymentURL:"store.vercel.app"}));
  expect(await screen.findByText("Deployment Ready")).toBeTruthy();
  expect(screen.getByText("ID: d-ready")).toBeTruthy();
  expect(onUpdated).toHaveBeenCalledOnce();
});

it("shows a failed event fallback using its localized status label", async () => {
  const previousLanguage = localStorage.getItem("lc-lang");
  localStorage.setItem("lc-lang", "id");
  try {
    view();
    await screen.findByRole("option", {name:"v"});
    const handler = vi.mocked(EventsOn).mock.calls.find(([event]) => event === "frontend-status")?.[1] as ((data: unknown) => void) | undefined;
    act(() => handler?.({projectID:"local-1", status:"failed"}));
    expect((await screen.findByRole("alert")).textContent).toMatch(/Penerapan gagal dengan status: failed/);
  } finally {
    if (previousLanguage === null) localStorage.removeItem("lc-lang");
    else localStorage.setItem("lc-lang", previousLanguage);
  }
});

it("shows an in-progress outcome from a queued event", async () => {
  view();
  await screen.findByRole("option", {name:"v"});
  const handler = vi.mocked(EventsOn).mock.calls.find(([event]) => event === "frontend-status")?.[1] as ((data: unknown) => void) | undefined;
  act(() => handler?.({projectID:"local-1", status:"syncing", readyState:"QUEUED", deploymentID:"d-queued"}));
  expect((await screen.findByRole("status")).textContent).toContain("Deployment In Progress (QUEUED)");
  expect(screen.getByText("ID: d-queued")).toBeTruthy();
});

it("reports a rejected reconciliation request", async () => {
  const unknownProject = {...project, deployment:{operationID:"op-1"}} as ProjectState;
  vi.mocked(RecoverFrontendDeployment).mockRejectedValue(new Error("reconciliation unavailable"));
  view(unknownProject);
  await screen.findByRole("option", {name:"v"});
  const handler = vi.mocked(EventsOn).mock.calls.find(([event]) => event === "frontend-status")?.[1] as ((data: unknown) => void) | undefined;
  act(() => handler?.({projectID:"local-1", status:"unknown", error:"reconcile required"}));
  fireEvent.click(screen.getByRole("button", {name:/reconcile deployment status/i}));
  expect((await screen.findByRole("alert")).textContent).toMatch(/reconciliation unavailable/);
  expect(RecoverFrontendDeployment).toHaveBeenCalledWith("local-1", "op-1");
});

it("does not disconnect when confirmation is canceled", async () => {
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  try {
    view();
    await screen.findByRole("option", {name:"v"});
    fireEvent.click(screen.getByRole("button", {name:/disconnect/i}));
    expect(confirm).toHaveBeenCalledOnce();
    expect(DisconnectFrontend).not.toHaveBeenCalled();
  } finally {
    confirm.mockRestore();
  }
});

it("disconnects only after confirmation", async () => {
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  try {
    view();
    await screen.findByRole("option", {name:"v"});
    fireEvent.click(screen.getByRole("button", {name:/disconnect/i}));
    await waitFor(() => expect(DisconnectFrontend).toHaveBeenCalledWith("local-1"));
  } finally {
    confirm.mockRestore();
  }
});

it.each([
  ["project ID", "projectID", ""],
  ["environment key", "envKey", ""],
])("refuses resumed deployment when %s metadata is missing before writing", async (_field, field, value) => {
  const resumeProject = {
    ...project,
    deployment:{deploymentID:"d-resume", status:"syncing"},
    config:{...project.config, frontend:{...project.config?.frontend, [field]:value}},
  } as ProjectState;
  view(resumeProject);
  await screen.findByRole("option", {name:"v"});
  expect(screen.getByLabelText(/Vercel Project ID/)).toBeTruthy();
  if (field === "envKey") {
    fireEvent.change(screen.getByLabelText(/Environment Variable Name/), {target:{value:""}});
  }
  fireEvent.click(screen.getByRole("button", {name:/check deployment/i}));
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toMatch(field === "projectID" ? /Vercel Project ID is required/ : /Environment variable key is required/);
  expect(ConnectFrontend).not.toHaveBeenCalled();
  expect(SyncFrontendDeployment).not.toHaveBeenCalled();
});

it("prepares static artifact delivery with the current revision", async () => {
  const staticProject = {...project, config:{...project.config, vercelDelivery:{deliveryMode:"static"}}} as ProjectState;
  vi.mocked(PrepareVercelStaticDeployment).mockResolvedValue(vercel.DeploymentPreparation.createFrom({...prep, deliveryMode:"static", fileCount:4, totalBytes:1200, artifactID:"artifact-1"}));
  view(staticProject);
  await screen.findByRole("option", {name:"v"});
  fireEvent.click(screen.getByRole("button", {name:/review deployment/i}));
  await waitFor(() => expect(PrepareVercelStaticDeployment).toHaveBeenCalledWith("local-1", 8));
  expect(screen.getByText(/artifact-1/)).toBeTruthy();
  expect(screen.getByText(/4 files/)).toBeTruthy();
});

it("meninjau penerapan tersimpan dalam Bahasa Indonesia tanpa deploy sebelum konfirmasi", async () => {
  const previousLanguage = localStorage.getItem("lc-lang");
  localStorage.setItem("lc-lang", "id");
  try {
    vi.mocked(PrepareVercelDeployment).mockResolvedValue(prep);
    view();
    await screen.findByRole("option", {name:"v"});
    fireEvent.click(screen.getByRole("button", {name:/Tinjau penerapan/}));
    const review = await screen.findByRole("region", {name:"Tinjauan penerapan"});
    expect(within(review).getByRole("heading", {name:"Tinjau penerapan Vercel"})).toBeTruthy();
    expect(within(review).getByText("Proyek Vercel")).toBeTruthy();
    expect(within(review).getByText("store-web (prj_1)")).toBeTruthy();
    expect(within(review).getByText("preview · feature/cart")).toBeTruthy();
    expect(within(review).getByRole("button", {name:"Setujui dan terapkan"})).toBeTruthy();
    expect(DeployFrontend).not.toHaveBeenCalled();
  } finally {
    if (previousLanguage === null) localStorage.removeItem("lc-lang");
    else localStorage.setItem("lc-lang", previousLanguage);
  }
});
