import React from "react";
import { motion } from "framer-motion";
import type { useRecovery } from "../lib/useRecovery";
import { Plus, Box, Rocket } from "lucide-react";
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

  return (
    <div className={`flex-1 min-h-screen bg-bg text-fg transition-[margin] duration-200 ${sidebarOpen ? "ml-[56px] min-[541px]:ml-[220px]" : "ml-[56px]"}`}>
      {/* Header */}
      <div className="flex flex-wrap gap-3 items-center justify-between px-6 py-4 border-b border-line bg-bg sticky top-0 z-10">
        <div>
          <h1 className="text-lg font-bold tracking-tight text-fg">
            LocalCloud
          </h1>
          <p className="text-[10px] text-muted font-mono">
            {t.projectsManaged(projects.length)}
          </p>
        </div>
        <button
          onClick={onAddProject}
          className="flex items-center gap-2 px-4 py-2.5 bg-accent hover:bg-accent-strong active:scale-[0.98] rounded-xl text-xs font-bold font-mono text-white transition-all cursor-pointer border border-accent/20"
        >
          <Plus className="w-3.5 h-3.5" aria-hidden />
          {t.addProject}
        </button>
      </div>

      <div className="p-4 sm:p-6">
        {(projects.length > 0 || recovery.login || recovery.error) && (
          <section aria-label={t.recoveryLabel} className="mb-5 flex flex-wrap items-center gap-x-5 gap-y-2 border-b border-line pb-4 text-xs">
            <button
              onClick={recovery.start}
              disabled={recovery.busy || !recovery.selected.length}
              aria-busy={recovery.busy}
              className="group flex min-h-11 items-center gap-2 rounded-xl bg-fg px-4 font-bold text-bg disabled:opacity-50 enabled:cursor-pointer motion-safe:transition-transform motion-safe:enabled:active:scale-95"
            >
              <Rocket aria-hidden className="size-4 motion-safe:transition-transform motion-safe:duration-200 motion-safe:group-hover:translate-x-0.5 motion-safe:group-hover:-translate-y-1 motion-safe:group-hover:rotate-12" />
              {recovery.busy ? t.starting : t.bringOnline}
              <span className="rounded-md bg-bg/15 px-2 py-1 tabular-nums">{recovery.selected.length}</span>
            </button>
            <label className="flex min-h-11 cursor-pointer items-center gap-2">
              <input type="checkbox" className="size-4 shrink-0 accent-accent" checked={!!recovery.login}
                disabled={recovery.login === undefined} onChange={e => recovery.toggleLogin(e.target.checked)} />
              {t.loginRecovery}
            </label>
            <p className="w-full text-muted">{t.recoveryHint}</p>
            {recovery.error && <p role="alert" className="w-full break-words text-bad-fg">{recovery.error}</p>}
          </section>
        )}
        {/* Empty State */}
        {projects.length === 0 && (
          <motion.div
            initial={{ opacity: 0, y: 20 }}
            animate={{ opacity: 1, y: 0 }}
            className="flex flex-col items-center justify-center py-24 text-center"
          >
            <div className="w-16 h-16 rounded-xl bg-accent/10 border border-accent/20 flex items-center justify-center mb-6">
              <Box className="w-8 h-8 text-accent" aria-hidden />
            </div>
            <h2 className="text-lg font-bold text-fg mb-2">
              {t.noProjectsTitle}
            </h2>
            <p className="text-sm text-muted font-mono mb-6 max-w-sm">
              {t.noProjectsBody}
            </p>
            <button
              onClick={onAddProject}
              className="px-6 py-3 bg-accent hover:bg-accent-strong active:scale-[0.98] rounded-xl text-sm font-bold font-mono text-white transition-all cursor-pointer"
            >
              {t.addFirstProject}
            </button>
          </motion.div>
        )}

        {/* Project Grid */}
        <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4 mb-6">
            {projects.map((project) => (
              <ProjectCard
                key={project.projectID}
                project={project}
                isSelected={recovery.selected.includes(project.projectID)}
                onToggleRecovery={recovery.toggle}
                feedback={recovery.feedback[project.projectID]}
                onStart={onStart}
                onStop={onStop}
                onRemove={onRemove}
                onUpdated={onUpdated}
                onSelect={onSelectProject}
              />
            ))}
        </div>

      </div>
    </div>
  );
};

export default Dashboard;
