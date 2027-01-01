import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
afterEach(() => localStorage.removeItem("lc-lang"));
import { LangProvider } from "../i18n";
import type { ProjectState } from "../types";
import { Sidebar } from "./Sidebar";
it("localizes infrastructure and vault navigation while collapsed and expanded", () => {
localStorage.setItem("lc-lang", "id");
const onOpenInfrastructure = vi.fn();
const onOpenVault = vi.fn();
const renderSidebar = (open: boolean) => render(<LangProvider><Sidebar projects={[]} selectedProjectID={null} view="dashboard" open={open} onToggle={() => {}} onSelectProject={() => {}} onAddProject={() => {}} onOpenSettings={() => {}} onOpenInfrastructure={onOpenInfrastructure} onOpenVault={onOpenVault} onNavigateDashboard={() => {}} /></LangProvider>);
const { unmount } = renderSidebar(false);
expect(screen.getByRole("button", { name: "Infrastruktur" }).getAttribute("title")).toBe("Infrastruktur");
expect(screen.getByRole("button", { name: "Brankas & peringatan" }).getAttribute("title")).toBe("Brankas & peringatan");
fireEvent.click(screen.getByRole("button", { name: "Infrastruktur" }));
fireEvent.click(screen.getByRole("button", { name: "Brankas & peringatan" }));
expect(onOpenInfrastructure).toHaveBeenCalledOnce();
expect(onOpenVault).toHaveBeenCalledOnce();
unmount();
renderSidebar(true);
expect(screen.getByRole("button", { name: "Infrastruktur" }).textContent).toContain("Infrastruktur");
expect(screen.getByRole("button", { name: "Brankas & peringatan" }).textContent).toContain("Brankas & peringatan");
});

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
