import React from "react";
import { useReducedMotion } from "framer-motion";
import type { useRecovery } from "../lib/useRecovery";
import { Plus, Power, Network } from "lucide-react";
import { ProjectCard } from "../components/ProjectCard";
import { useT } from "../i18n";
import type { ProjectState } from "../types";

interface DashboardProps {
  recovery: ReturnType<typeof useRecovery>;
  sidebarOpen: boolean;
  projects: ProjectState[];
  onSelectProject: (projectID: string) => void;
  onStart: (projectID: string) => void;
  onStop: (projectID: string) => void;
  onRemove: (projectID: string) => void;
  onUpdated: () => void;
  onAddProject: () => void;
}

function NetworkDiagram() {
  const reduced = useReducedMotion();
  const route = "M66 86h28q10 0 10-10V51q0-10 10-10h42q10 0 10 10v25q0 10 10 10h36";
  return (
    <svg aria-hidden viewBox="0 0 280 146" className="w-full max-w-[280px] text-accent" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="2">
      <g className="text-line-strong" strokeWidth="1">
        <path d="M8 41h264M8 86h264M8 126h264M38 10v126M135 10v126M242 10v126" strokeDasharray="2 6" />
        <path d="M38 105v12q0 9 9 9h186q9 0 9-9v-12" />
      </g>
      <path d={route} />
      {!reduced && <circle r="4" fill="currentColor" className="stroke-surface">
        <animateMotion path={route} dur="1.35s" repeatCount="1" />
      </circle>}
      <g className="fill-raised stroke-fg">
        <rect x="10" y="64" width="56" height="40" rx="6" />
        <path d="M29 112h18m-9-8v8M20 76l6 5-6 5m11 0h10" />
        <rect x="211" y="64" width="60" height="42" rx="6" />
        <path d="M211 76h60m-52-6h1m5 0h1" />
      </g>
      <path className="fill-surface" d="M119 55a13 13 0 0 1-2-26 19 19 0 0 1 37 5 11 11 0 0 1-2 21Z" />
      <path d="M131 36l-5 5 5 5m8-10 5 5-5 5M223 86h36m-36 9h21" />
      <circle cx="135" cy="126" r="4" className="fill-surface" />
    </svg>
  );
}

export const Dashboard: React.FC<DashboardProps> = ({
  recovery,
  sidebarOpen,
  projects,
  onSelectProject,
  onStart,
  onStop,
  onRemove,
  onUpdated,
  onAddProject,
}) => {
  const t = useT();

  const hasProjects = projects.length > 0;
  const primary = "inline-flex h-10 items-center justify-center gap-2 rounded-lg bg-accent px-4 text-sm font-semibold text-on-accent enabled:hover:bg-accent-strong motion-safe:transition-colors disabled:opacity-50 disabled:cursor-not-allowed";
  return (
    <main className={`workspace ${sidebarOpen ? "rail-open" : ""}`}>
      <div className="page-frame">
        <header className="mb-6 flex flex-wrap items-center justify-between gap-3">
          <h1 className="text-[28px] font-semibold tracking-tight">{t.overview}</h1>
          {hasProjects && <button onClick={onAddProject} className="inline-flex h-10 items-center gap-2 rounded-lg border border-line bg-surface px-4 text-sm font-medium hover:border-line-strong hover:bg-raised">
            <Plus size={16} aria-hidden />{t.addProject}
          </button>}
        </header>
        {(hasProjects || recovery.login || recovery.error) && (
          <section aria-label={t.recoveryLabel} className="mb-7 rounded-2xl border border-line bg-surface">
            <div className="flex flex-wrap items-center gap-4 p-5">
              <div className="grid size-11 place-items-center rounded-xl bg-accent/10 text-accent"><Network size={22} aria-hidden /></div>
              <div className="min-w-0 flex-[1_1_15rem]">
                <div className="flex flex-wrap items-center gap-x-3">
                  <h2 className="text-lg font-semibold tracking-tight">{t.recoveryLabel}</h2>
                  <span className="text-xs font-medium tabular-nums text-muted">{t.selectionCount(recovery.selected.length, projects.length)}</span>
                </div>
                <p className="mt-1 text-[13px] leading-5 text-muted">{t.recoveryHint}</p>
              </div>
              <button onClick={recovery.start} disabled={recovery.busy || !recovery.selected.length} aria-busy={recovery.busy} className={primary}>
                <Power size={16} aria-hidden />{recovery.busy ? t.starting : t.bringOnline}
              </button>
            </div>
            <label className="flex min-h-12 cursor-pointer items-center gap-3 rounded-b-2xl border-t border-line bg-raised px-5 py-2 text-[13px]">
              <input type="checkbox" className="size-4 shrink-0 accent-accent" checked={!!recovery.login}
                disabled={recovery.login === undefined} onChange={e => recovery.toggleLogin(e.target.checked)} />
              {t.loginRecovery}
            </label>
            {recovery.error && <p role="alert" className="p-4 text-sm text-bad-fg [overflow-wrap:anywhere]">{recovery.error}</p>}
          </section>
        )}
        {!hasProjects ? (
          <section className="flex min-h-[min(63vh,540px)] flex-col items-center justify-center rounded-2xl border border-line bg-surface px-5 py-12 text-center">
            <NetworkDiagram />
            <h2 className="mt-6 text-[22px] font-semibold tracking-tight">{t.noProjectsTitle}</h2>
            <p className="mb-6 mt-2 max-w-sm text-sm leading-6 text-muted">{t.noProjectsBody}</p>
            <button onClick={onAddProject} className={primary}><Plus size={16} aria-hidden />{t.addFirstProject}</button>
          </section>
        ) : (
          <section>
            <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-lg font-semibold tracking-tight">{t.projectsLabel}</h2>
              <span className="text-xs tabular-nums text-muted">{t.projectsManaged(projects.length)}</span>
            </div>
            <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,320px),1fr))] gap-4">
              {projects.map(project => (
                <ProjectCard key={project.projectID} project={project}
                  isSelected={recovery.selected.includes(project.projectID)} onToggleRecovery={recovery.toggle}
                  feedback={recovery.feedback[project.projectID]} onStart={onStart} onStop={onStop}
                  onRemove={onRemove} onUpdated={onUpdated} onSelect={onSelectProject} />
              ))}
            </div>
          </section>
        )}
      </div>
    </main>
  );
};

export default Dashboard;
