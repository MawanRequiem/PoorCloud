import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { LangProvider } from "../i18n";
import type { ProjectState } from "../types";
import { Sidebar } from "./Sidebar";

it("opens the exact service and exposes selection when its project is active", () => {
  const onSelectProject = vi.fn();
  const projects: ProjectState[] = [{
    projectID: "p", name: "API", status: "running", tunnelStatus: "CONNECTED", port: 3000,
    services: [{ serviceID: "api", role: "backend", port: 8000, status: "running", health: "healthy" }],
  } as ProjectState];
  render(<LangProvider><Sidebar projects={projects} selectedProjectID="p" selectedServiceID="api" view="project-detail" open onToggle={() => {}} onSelectProject={onSelectProject} onAddProject={() => {}} onOpenSettings={() => {}} onOpenInfrastructure={() => {}} onOpenVault={() => {}} onNavigateDashboard={() => {}} /></LangProvider>);
  const expand = screen.getByRole("button", { name: "Expand services for API" });
  expect(expand.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(expand);
  const service = screen.getByRole("button", { name: /API · api · backend · :8000/ });
  expect(service.getAttribute("aria-current")).toBe("page");
  fireEvent.click(service);
  expect(onSelectProject).toHaveBeenCalledWith("p", "api");
});
