import { LayoutDashboard, Plus, PanelLeftClose, PanelLeftOpen, Settings, Boxes, Shield } from "lucide-react";
import type { ProjectState } from "../types";
import { StatusDot } from "./StatusDot";
import { useT } from "../i18n";

interface SidebarProps {
  projects: ProjectState[];
  selectedProjectID: string | null;
  view: "dashboard" | "project-detail" | "settings" | "infrastructure" | "vault";
  open: boolean;
  onToggle: () => void;
  onSelectProject: (projectID: string) => void;
  onAddProject: () => void;
  onOpenSettings: () => void;
  onOpenInfrastructure: () => void;
  onOpenVault: () => void;
  onNavigateDashboard: () => void;
}

export function Sidebar({ projects, selectedProjectID, view, open, onToggle, onSelectProject, onAddProject, onOpenSettings, onNavigateDashboard, onOpenInfrastructure, onOpenVault }: SidebarProps) {
  const t = useT();
  const toggle = open ? t.collapseMenu : t.expandMenu;
  const link = open ? 'rail-link' : 'rail-link justify-center';
  return (
    <nav aria-label={t.appName} className={`fixed inset-y-0 left-0 z-30 flex select-none flex-col border-r border-line bg-surface p-2 ${open ? 'w-[var(--drawer)]' : 'w-[var(--rail)]'}`}>
      <div className={`flex items-center pb-4 pt-2 ${open ? 'justify-between pl-2' : 'flex-col gap-1'}`}>
        <button onClick={onNavigateDashboard} aria-label={t.appName} className="group flex min-h-11 min-w-11 items-center justify-center gap-2 rounded-lg text-base font-bold tracking-tight">
          <svg viewBox="0 0 36 36" className="size-8 text-accent" fill="none" aria-hidden>
            <rect width="36" height="36" rx="11" fill="currentColor" />
            <g className="text-on-accent" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round">
              <path d="M11 23a5 5 0 0 1 0-10 7.5 7.5 0 0 1 14 1 4.5 4.5 0 0 1 0 9h-3" />
              <path className="motion-safe:transition-transform motion-safe:group-hover:-translate-y-0.5" d="M17 27V16m-4 4 4-4 4 4" />
            </g>
          </svg>
          {open && t.appName}
        </button>
        <button onClick={onToggle} aria-label={toggle} aria-expanded={open} title={toggle} className="grid size-11 place-items-center rounded-lg text-muted hover:bg-raised hover:text-fg">
          {open ? <PanelLeftClose size={17} aria-hidden /> : <PanelLeftOpen size={17} aria-hidden />}
        </button>
      </div>
      <button onClick={onNavigateDashboard} title={t.overview} aria-label={t.overview} aria-current={view === 'dashboard' ? 'page' : undefined} className={link}>
        <LayoutDashboard size={17} aria-hidden />{open && t.overview}
      </button>
      <button onClick={onOpenInfrastructure} title="Infrastructure" aria-label="Infrastructure" aria-current={view === 'infrastructure' ? 'page' : undefined} className={link}><Boxes size={17} aria-hidden />{open && 'Infrastructure'}</button>
      <button onClick={onOpenVault} title="Vault & alerts" aria-label="Vault & alerts" aria-current={view === 'vault' ? 'page' : undefined} className={link}><Shield size={17} aria-hidden />{open && 'Vault & alerts'}</button>
      <div className="mt-4 flex min-h-0 flex-1 flex-col border-t border-line pt-3">
        <div className={`flex items-center ${open ? 'justify-between pl-3' : 'justify-center'}`}>
          {open && <h2 className="text-xs font-semibold text-faint">{t.projectsLabel}</h2>}
          <button onClick={onAddProject} title={t.addProject} aria-label={t.addProject} className="grid size-11 place-items-center rounded-lg text-muted hover:bg-raised hover:text-fg"><Plus size={18} aria-hidden /></button>
        </div>
        <div className="min-h-0 overflow-y-auto p-0.5">
          {open && !projects.length && <p className="px-3 py-2 text-xs text-faint">{t.noProjectsTitle}</p>}
          {projects.map(project => {
            const name = project.name || t.untitled;
            const status = project.status === 'running' ? project.tunnelStatus || 'CONNECTING' : 'DISCONNECTED';
            return (
              <button key={project.projectID} onClick={() => onSelectProject(project.projectID)}
                title={`${name} · :${project.port}`} aria-label={`${name} · :${project.port} · ${status}`}
                aria-current={view === 'project-detail' && project.projectID === selectedProjectID ? 'page' : undefined}
                className={`${link} focus-visible:-outline-offset-2`}>
                {open ? <><StatusDot status={status} showLabel={false} /><span className="flex-1 truncate text-left">{name}</span><span className="font-mono text-xs text-faint">:{project.port}</span></> : (
                  <span className="relative font-semibold uppercase">{Array.from(name)[0]}<span className="absolute -right-2.5 -top-0.5"><StatusDot status={status} showLabel={false} /></span></span>
                )}
              </button>
            );
          })}
        </div>
      </div>
      <div className="mt-3 border-t border-line py-2">
        <button onClick={onOpenSettings} title={t.settings} aria-label={t.settings} aria-current={view === 'settings' ? 'page' : undefined} className={link}>
          <Settings size={18} aria-hidden />{open && t.settings}
        </button>
      </div>
    </nav>
  );
}

export default Sidebar;
