import { Settings, Plus, PanelLeftClose, PanelLeftOpen } from "lucide-react";
import { motion } from "framer-motion";
import type { ProjectState } from "../types";
import { StatusDot } from "./StatusDot";
import { useT } from "../i18n";
import logo from "../assets/images/logo-universal.png";

interface SidebarProps {
  projects: ProjectState[];
  selectedProjectID: string | null;
  open: boolean;
  onToggle: () => void;
  onSelectProject: (projectID: string) => void;
  onAddProject: () => void;
  onOpenSettings: () => void;
  onNavigateDashboard?: () => void;
}

export const Sidebar: React.FC<SidebarProps> = ({
  projects,
  selectedProjectID,
  open,
  onToggle,
  onSelectProject,
  onAddProject,
  onOpenSettings,
  onNavigateDashboard,
}) => {
  const t = useT();

  return (
    <motion.div
      className="fixed left-0 top-0 h-full bg-surface border-r border-line flex flex-col select-none z-30 transition-[width] duration-200 ease-out"
      animate={{ width: open ? 220 : 56 }}
      transition={{ duration: 0.2, ease: "easeOut" }}
    >
      {/* Logo + toggle */}
      <div className="flex items-center gap-3 px-3 border-b border-line h-14 shrink-0">
        <div
          onClick={onNavigateDashboard}
          title="Go to Dashboard"
          className="flex items-center gap-3 cursor-pointer flex-1 min-w-0"
        >
          <img src={logo} className="w-7 h-auto shrink-0" alt={t.appName} />
          {open && (
            <span className="flex-1 text-sm font-bold text-fg tracking-tight whitespace-nowrap">
              {t.appName}
            </span>
          )}
        </div>
        <button
          onClick={onToggle}
          aria-label={open ? "Collapse sidebar" : "Expand sidebar"}
          aria-expanded={open}
          title={open ? "Sembunyikan menu" : "Tampilkan menu"}
          className="shrink-0 cursor-pointer rounded-lg p-1.5 text-muted hover:text-fg hover:bg-line/50 transition-colors"
        >
          {open ? (
            <PanelLeftClose className="w-4 h-4" aria-hidden />
          ) : (
            <PanelLeftOpen className="w-4 h-4" aria-hidden />
          )}
        </button>
      </div>

      {/* Project List */}
      <div className="flex-1 overflow-y-auto py-2">
        {open && (
          <p className="px-3 mb-2 text-[9px] font-bold text-muted uppercase tracking-wider font-mono">
            Projects
          </p>
        )}

        {projects.length === 0 && open && (
          <p className="px-3 text-[10px] text-faint font-mono italic">
            {t.noProjectsTitle}
          </p>
        )}

        {projects.map((project) => {
          const isActive = project.projectID === selectedProjectID;
          // Truthful: the dot reflects the real tunnel status, not "running == green".
          const dotStatus =
            project.status === "running"
              ? project.tunnelStatus || "CONNECTING"
              : "DISCONNECTED";
          return (
            <button
              key={project.projectID}
              onClick={() => onSelectProject(project.projectID)}
              title={open ? undefined : `${project.name || t.untitled} · :${project.port}`}
              className={`w-full flex items-center gap-3 px-3 py-2.5 cursor-pointer transition-all border-l-2 ${
                isActive
                  ? "border-accent bg-accent/10"
                  : "border-transparent hover:bg-line/40"
              }`}
            >
              <StatusDot status={dotStatus} showLabel={false} />
              {open && (
                <div className="flex-1 min-w-0 text-left">
                  <p className="text-xs font-medium text-fg truncate">
                    {project.name || t.untitled}
                  </p>
                  <p className="text-[9px] text-faint font-mono">:{project.port}</p>
                </div>
              )}
            </button>
          );
        })}
      </div>

      {/* Actions */}
      <div className="border-t border-line">
        <button
          onClick={onAddProject}
          title={t.addProject}
          className={`w-full flex items-center gap-3 px-3 py-3 cursor-pointer hover:bg-line/40 transition-colors border-l-2 border-transparent ${open ? "" : "justify-center"}`}
        >
          <Plus className="w-4 h-4 shrink-0 text-accent" aria-hidden />
          {open && (
            <span className="text-xs font-medium text-fg whitespace-nowrap">
              {t.addProject}
            </span>
          )}
        </button>

        <button
          onClick={onOpenSettings}
          title={t.settings}
          className={`w-full flex items-center gap-3 px-3 py-3 cursor-pointer hover:bg-line/40 transition-colors border-l-2 border-transparent ${open ? "" : "justify-center"}`}
        >
          <Settings className="w-4 h-4 shrink-0 text-muted" aria-hidden />
          {open && (
            <span className="text-xs font-medium text-muted whitespace-nowrap">
              {t.settings}
            </span>
          )}
        </button>
      </div>
    </motion.div>
  );
};

export default Sidebar;
