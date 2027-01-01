import { useState } from "react";
import { ChevronDown, ChevronRight, LayoutDashboard, Plus, PanelLeftClose, PanelLeftOpen, Settings, Boxes, Shield } from "lucide-react";
import type { ProjectState } from "../types";
import { StatusDot } from "./StatusDot";
import { useLang } from "../i18n";

interface SidebarProps {
  projects: ProjectState[];
  selectedProjectID: string | null;
  selectedServiceID?: string;
  view: "dashboard" | "project-detail" | "settings" | "infrastructure" | "vault";
  open: boolean;
  onToggle: () => void;
  onSelectProject: (projectID: string, serviceID?: string) => void;
  onAddProject: () => void;
  onOpenSettings: () => void;
  onOpenInfrastructure: () => void;
  onOpenVault: () => void;
  onNavigateDashboard: () => void;
}

export function Sidebar({ projects, selectedProjectID, selectedServiceID, view, open, onToggle, onSelectProject, onAddProject, onOpenSettings, onNavigateDashboard, onOpenInfrastructure, onOpenVault }: SidebarProps) {
  const { lang, t } = useLang();
  const text = lang === "id" ? (_en: string, id: string) => id : (en: string, _id: string) => en;
  const toggle = open ? t.collapseMenu : t.expandMenu;
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set());
  const link = open ? "rail-link" : "rail-link justify-center";
  return (
    <nav aria-label={t.appName} className={`fixed inset-y-0 left-0 z-30 flex select-none flex-col border-r border-line bg-surface p-2 ${open ? "w-[var(--drawer)]" : "w-[var(--rail)]"}`}>
      <div className={`flex items-center pb-4 pt-2 ${open ? "justify-between pl-2" : "flex-col gap-1"}`}>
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
      <button onClick={onNavigateDashboard} title={t.overview} aria-label={t.overview} aria-current={view === "dashboard" ? "page" : undefined} className={link}>
        <LayoutDashboard size={17} aria-hidden />{open && t.overview}
      </button>
      <button onClick={onOpenInfrastructure} title={text("Infrastructure", "Infrastruktur")} aria-label={text("Infrastructure", "Infrastruktur")} aria-current={view === "infrastructure" ? "page" : undefined} className={link}><Boxes size={17} aria-hidden />{open && text("Infrastructure", "Infrastruktur")}</button>
      <button onClick={onOpenVault} title={t.vaultTitle} aria-label={t.vaultTitle} aria-current={view === "vault" ? "page" : undefined} className={link}><Shield size={17} aria-hidden />{open && t.vaultTitle}</button>
      <div className="mt-4 flex min-h-0 flex-1 flex-col border-t border-line pt-3">
        <div className={`flex items-center ${open ? "justify-between pl-3" : "justify-center"}`}>
          {open && <h2 className="text-xs font-semibold text-faint">{t.projectsLabel}</h2>}
          <button onClick={onAddProject} title={t.addProject} aria-label={t.addProject} className="grid size-11 place-items-center rounded-lg text-muted hover:bg-raised hover:text-fg"><Plus size={18} aria-hidden /></button>
        </div>
        <div className="min-h-0 overflow-y-auto p-0.5">
          {open && !projects.length && <p className="px-3 py-2 text-xs text-faint">{t.noProjectsTitle}</p>}
          {projects.map(project => {
            const name = project.name || t.untitled;
            const status = project.status === "running" ? project.tunnelStatus || "CONNECTING" : "DISCONNECTED";
            const isExpanded = expanded.has(project.projectID);
            return <div key={project.projectID}>
              <div className={`flex items-center gap-1 ${open ? "" : "flex-col"}`}>
                {!!project.services?.length && <button className="panel-icon" aria-label={text(`Expand services for ${name}`, `Tampilkan layanan ${name}`)} aria-expanded={isExpanded} onClick={() => setExpanded(old => { const next = new Set(old); if (isExpanded) next.delete(project.projectID); else next.add(project.projectID); return next; })}>{isExpanded ? <ChevronDown size={15} /> : <ChevronRight size={15} />}</button>}
                <button onClick={() => onSelectProject(project.projectID)} title={`${name} · :${project.port}`} aria-label={`${name} · :${project.port} · ${status}`} aria-current={view === "project-detail" && project.projectID === selectedProjectID && !selectedServiceID ? "page" : undefined} className={`${link} min-w-0 focus-visible:-outline-offset-2`}>
                  {open ? <><StatusDot status={status} showLabel={false} /><span className="flex-1 truncate text-left">{name}</span><span className="font-mono text-xs text-faint">:{project.port}</span></> : <span className="relative font-semibold uppercase">{Array.from(name)[0]}<span className="absolute -right-2.5 -top-0.5"><StatusDot status={status} showLabel={false} /></span></span>}
                </button>
              </div>
              {isExpanded && <div className={`${open ? "pl-3" : ""} min-w-0`} role="group" aria-label={text(`${name} services`, `Layanan ${name}`)}>{project.services?.map(service => <button key={service.serviceID} onClick={() => onSelectProject(project.projectID, service.serviceID)} aria-current={view === "project-detail" && project.projectID === selectedProjectID && selectedServiceID === service.serviceID ? "page" : undefined} aria-label={`${name} · ${service.serviceID} · ${service.role} · :${service.port} · ${service.status}`} title={`${service.role} · :${service.port}`} className={`${link} min-w-0 focus-visible:-outline-offset-2`}><span className="size-2 shrink-0 rounded-full" aria-hidden style={{ backgroundColor: service.status === "running" ? "var(--ok-fg)" : service.status === "failed" ? "var(--bad-fg)" : "var(--faint)" }} /><span className={`${open ? "flex-1 truncate text-left" : "sr-only"}`}>{service.serviceID}</span><span className={open ? "font-mono text-xs text-faint" : "font-mono"}>{open ? `:${service.port}` : Array.from(service.serviceID)[0]}</span></button>)}</div>}
            </div>;
          })}
        </div>
      </div>
      <div className="mt-3 border-t border-line py-2">
        <button onClick={onOpenSettings} title={t.settings} aria-label={t.settings} aria-current={view === "settings" ? "page" : undefined} className={link}>
          <Settings size={18} aria-hidden />{open && t.settings}
        </button>
      </div>
    </nav>
  );
}

export default Sidebar;
