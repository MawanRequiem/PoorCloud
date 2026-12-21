import React, { useEffect, useRef } from "react";
import { motion } from "framer-motion";
import { Plus, Box } from "lucide-react";
import { ProjectCard } from "../components/ProjectCard";
import { useT } from "../i18n";
import { animate, stagger } from "animejs";
import type { ProjectState } from "../types";

interface DashboardProps {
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
  const rootRef = useRef<HTMLDivElement>(null);
  const prevCount = useRef(0);

  // Anime.js v4: staggered entrance when a card joins the grid
  // (keyed on count so live stat refreshes never re-trigger it).
  useEffect(() => {
    if (projects.length === 0 || projects.length === prevCount.current) {
      prevCount.current = projects.length;
      return;
    }
    prevCount.current = projects.length;
    const els = rootRef.current?.querySelectorAll(".project-card");
    if (!els?.length) return;
    const anim = animate(els, {
      opacity: [0, 1],
      translateY: [16, 0],
      delay: stagger(60),
      duration: 420,
      ease: "outExpo",
    });
  }, [projects.length]);

  return (
    <div className={`flex-1 min-h-screen bg-bg text-fg transition-[margin] duration-200 ${sidebarOpen ? "ml-[220px]" : "ml-[56px]"}`}>
      {/* Header */}
      <div className="flex items-center justify-between px-6 py-4 border-b border-line bg-bg/80 backdrop-blur-sm sticky top-0 z-10">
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

      <div className="p-6">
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
