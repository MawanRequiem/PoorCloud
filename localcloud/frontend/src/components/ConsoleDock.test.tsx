import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { ListProjectActivity } from "../../wailsjs/go/main/App";
import type { ProjectState } from "../types";
import { LangProvider } from "../i18n";
import { ConsoleDock } from "./ConsoleDock";

vi.mock("../../wailsjs/go/main/App", () => ({
  GetProjectLogs: vi.fn(async () => []),
  GetServiceLogs: vi.fn(async () => []),
  ListProjectActivity: vi.fn(async () => []),
}));
vi.mock("../../wailsjs/runtime/runtime", () => ({ EventsOn: () => () => {} }));

beforeEach(() => {
  vi.mocked(ListProjectActivity).mockReset();
  vi.mocked(ListProjectActivity).mockResolvedValue([]);
});

const project = (projectID: string, name: string): ProjectState => ({
  projectID, name, status: "running", tunnelStatus: "CONNECTED", port: 3000,
  services: [
    { serviceID: "api", role: "backend", port: 8000, status: "running", health: "healthy" },
    { serviceID: "web", role: "frontend", port: 3000, status: "stopped", health: "unknown" },
  ],
} as ProjectState);

it("filters real deployment operations and project service sources", async () => {
  vi.mocked(ListProjectActivity).mockImplementation(async id => id === "a" ? [
    { projectID: "a", serviceID: "api", kind: "git", status: "failed", operationID: "op-1", timestamp: 2 },
    { projectID: "a", serviceID: "web", kind: "git", status: "succeeded", operationID: "op-10", timestamp: 1 },
  ] : []);
  render(<LangProvider><ConsoleDock projects={[project("a", "API"), project("b", "Web")]} closed={false} onToggle={() => {}} onServiceChange={() => {}} /></LangProvider>);
  fireEvent.click(screen.getByRole("tab", { name: "Deployments" }));
  await screen.findAllByText("op-10");
  fireEvent.change(screen.getByRole("combobox", { name: "Operation" }), { target: { value: "op-1" } });
  expect(within(screen.getByRole("list")).getAllByText("failed")).toHaveLength(1);
  expect(within(screen.getByRole("list")).queryAllByText("succeeded")).toHaveLength(0);
  fireEvent.change(screen.getByRole("combobox", { name: "Operation" }), { target: { value: "" } });
  const sourceFilter = screen.getByRole("combobox", { name: "Source" });
  fireEvent.change(sourceFilter, { target: { value: within(sourceFilter).getByRole("option", { name: "API / web" }).getAttribute("value") ?? "" } });
  expect(within(screen.getByRole("list")).getAllByText("succeeded")).toHaveLength(1);
  expect(within(screen.getByRole("list")).queryByText("failed")).toBeNull();
  expect(screen.getByText("API / web")).toBeTruthy();
  await expect(ListProjectActivity).toHaveBeenCalledWith("b", "deployments");
});

it("filters identical project names by project ID", async () => {
  vi.mocked(ListProjectActivity).mockImplementation(async id => [{ projectID: id, kind: "git", status: "succeeded", operationID: `op-${id}`, timestamp: 1 }]);
  render(<LangProvider><ConsoleDock projects={[project("a", "Same"), project("b", "Same")]} closed={false} onToggle={() => {}} onServiceChange={() => {}} /></LangProvider>);
  fireEvent.click(screen.getByRole("tab", { name: "Deployments" }));
  await screen.findAllByText("op-b");
  const source = screen.getByRole("combobox", { name: "Source" });
  fireEvent.change(source, { target: { value: within(source).getByRole("option", { name: "Same (b)" }).getAttribute("value") ?? "" } });
  const list = screen.getByRole("list");
  expect(within(list).getByText("op-b")).toBeTruthy();
  expect(within(list).queryByText("op-a")).toBeNull();
});

it("loads only selected service activity and keeps service-scoped logs available", async () => {
  vi.mocked(ListProjectActivity).mockResolvedValue([
    { projectID: "a", serviceID: "api", kind: "command-exit", status: "failed", timestamp: 2 },
    { projectID: "a", serviceID: "web", kind: "command-started", status: "started", timestamp: 1 },
  ]);
  const projects = [project("a", "API")];
  const { rerender } = render(<LangProvider><ConsoleDock projects={projects} projectID="a" serviceID="api" closed={false} onToggle={() => {}} onServiceChange={() => {}} /></LangProvider>);
  const logs = screen.getByRole("tab", { name: "Logs" });
  fireEvent.keyDown(logs, { key: "ArrowRight" });
  expect(screen.getByRole("tab", { name: "Events" }).getAttribute("aria-selected")).toBe("true");
  await screen.findAllByText("command-exit");
  expect(screen.queryAllByText("command-started")).toHaveLength(0);
  expect(ListProjectActivity).toHaveBeenCalledWith("a", "events");
  fireEvent.click(screen.getByRole("tab", { name: "Logs" }));
  rerender(<LangProvider><ConsoleDock projects={projects} projectID="a" serviceID="api" closed={false} onToggle={() => {}} onServiceChange={() => {}} /></LangProvider>);
  expect(screen.getByRole("combobox", { name: "Log service" })).toHaveProperty("value", "api");
});

it("drops a removed pin and resets filters when the project changes", async () => {
  vi.mocked(ListProjectActivity).mockImplementation(async id => [{projectID:id,kind:"git",status:"succeeded",operationID:`op-${id}`,timestamp:1}]);
  const view = (projects: ProjectState[], projectID: string) => <LangProvider><ConsoleDock projects={projects} projectID={projectID} closed={false} onToggle={() => {}} onServiceChange={() => {}} /></LangProvider>;
  const a = project("a", "API");
  const b = project("b", "Web");
  const {rerender} = render(view([a,b], "a"));
  fireEvent.click(screen.getByRole("button", {name:"Pin log source"}));
  fireEvent.click(screen.getByRole("tab", {name:"Deployments"}));
  await screen.findAllByText("op-a");
  fireEvent.change(screen.getByRole("combobox", {name:"Operation"}), {target:{value:"op-a"}});
  rerender(view([b], "b"));
  await screen.findAllByText("op-b");
  expect(screen.getByRole("button", {name:"Pin log source"}).getAttribute("aria-pressed")).toBe("false");
  expect(screen.queryAllByText("op-a")).toHaveLength(0);
  expect(within(screen.getByRole("list")).getByText("op-b")).toBeTruthy();
  expect(ListProjectActivity).toHaveBeenCalledWith("b", "deployments");
});

it("filters actual event kinds without inventing severity", async () => {
  vi.mocked(ListProjectActivity).mockResolvedValue([
    { projectID: "a", serviceID: "api", kind: "command-exit", status: "failed", timestamp: 2 },
    { projectID: "a", serviceID: "web", kind: "command-started", status: "started", timestamp: 1 },
  ]);
  render(<LangProvider><ConsoleDock projects={[project("a", "API")]} closed={false} onToggle={() => {}} onServiceChange={() => {}} /></LangProvider>);
  fireEvent.click(screen.getByRole("tab", { name: "Events" }));
  await screen.findAllByText("command-started");
  expect(screen.getByRole("combobox", { name: "Event" })).toBeTruthy();
  expect(screen.queryByRole("combobox", { name: "Severity" })).toBeNull();
  fireEvent.change(screen.getByRole("combobox", { name: "Event" }), { target: { value: "command-exit" } });
  expect(screen.getAllByText("failed")).toHaveLength(1);
  expect(screen.getByRole("list").querySelectorAll("li")).toHaveLength(1);
});
