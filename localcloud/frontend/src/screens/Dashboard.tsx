import React, { useState } from "react";
import { motion, AnimatePresence } from "framer-motion";
import { Plus, Box, Copy, Check, ExternalLink } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { ProjectCard } from "../components/ProjectCard";
import { ResourceChart } from "../components/ResourceChart";
import { LogTerminal } from "../components/LogTerminal";
import { BrowserOpenURL } from "../../wailsjs/runtime/runtime";
import { useT } from "../i18n";
import type { ProjectState } from "../types";

interface DashboardProps {
  sidebarOpen: boolean;
  projects: ProjectState[];
  selectedProjectID: string | null;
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
  selectedProjectID,
  onSelectProject,
  onStart,
  onStop,
  onRemove,
  onUpdated,
  onAddProject,
}) => {
  const t = useT();
  const selectedProject = projects.find((p) => p.projectID === selectedProjectID);
  const [copied, setCopied] = useState(false);

  const handleCopy = async (url: string) => {
    if (!url) return;
    try {
      await navigator.clipboard.writeText(url);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {}
  };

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
          <AnimatePresence>
            {projects.map((project) => (
              <ProjectCard
                key={project.projectID}
                project={project}
                onStart={onStart}
                onStop={onStop}
                onRemove={onRemove}
                onUpdated={onUpdated}
                isSelected={project.projectID === selectedProjectID}
                onSelect={onSelectProject}
              />
            ))}
          </AnimatePresence>
        </div>

        {/* Expanded Detail Panel */}
        <AnimatePresence>
          {selectedProject && selectedProject.status === "running" && (
            <motion.div
              initial={{ opacity: 0, height: 0 }}
              animate={{ opacity: 1, height: "auto" }}
              exit={{ opacity: 0, height: 0 }}
              className="mt-4 space-y-4 overflow-hidden"
            >
              {/* URL Card */}
              {selectedProject.tunnelURL && (
                <div className="relative bg-surface/40 border border-emerald-500/30 rounded-xl p-5 backdrop-blur-lg">
                  <div className="flex justify-between items-start gap-4 flex-wrap">
                    <div className="flex-1 min-w-0">
                      <span className="text-[9px] font-bold text-ok-fg uppercase tracking-widest font-mono">
                        {t.publicUrlLabel}
                      </span>
                      <div className="mt-1">
                        <span className="text-base font-semibold text-white font-mono break-all">
                          {selectedProject.tunnelURL}
                        </span>
                      </div>
                    </div>
                    <QRCodeSVG
                      value={selectedProject.tunnelURL}
                      size={96}
                      bgColor="#ffffff"
                      fgColor="#0b0f17"
                      level="L"
                      aria-label={`QR code for ${selectedProject.tunnelURL}`}
                      className="rounded-lg shrink-0"
                    />
                    <div className="flex flex-col gap-2 shrink-0 self-center">
                      <button
                        onClick={() => handleCopy(selectedProject.tunnelURL)}
                        aria-label={copied ? t.copied : t.copy}
                        className="flex items-center gap-1.5 bg-bg hover:bg-surface border border-line hover:border-line-strong active:scale-98 text-xs font-semibold px-3 py-2 rounded-lg cursor-pointer transition-all"
                      >
                        {copied ? <Check className="w-3.5 h-3.5 text-ok-fg" aria-hidden /> : <Copy className="w-3.5 h-3.5 text-muted" aria-hidden />}
                        <span className="font-mono">{copied ? t.copied : t.copy}</span>
                      </button>
                      <button
                        onClick={() => BrowserOpenURL(selectedProject.tunnelURL)}
                        aria-label={`${t.open} ${selectedProject.tunnelURL}`}
                        className="flex items-center gap-1.5 bg-indigo-600 hover:bg-indigo-500 active:scale-98 text-xs font-semibold px-3 py-2 rounded-lg cursor-pointer transition-all"
                      >
                        <ExternalLink className="w-3.5 h-3.5" aria-hidden />
                        <span className="font-mono">{t.open}</span>
                      </button>
                    </div>
                  </div>
                </div>
              )}

              {/* Resource Charts */}
              <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                <ResourceChart
                  type="ram"
                  limit={selectedProject.memoryLimitMB || 1024}
                  projectID={selectedProject.projectID}
                  title={t.memoryChart}
                  limitLabel={t.limitLabelMb(selectedProject.memoryLimitMB || 1024)}
                />
                <ResourceChart
                  type="cpu"
                  limit={100}
                  projectID={selectedProject.projectID}
                  title={t.cpuChart}
                  limitLabel={t.limitLabelPct(100)}
                />
              </div>

              {/* Log Terminal */}
              <div className="h-[400px] flex">
                <LogTerminal projectID={selectedProject.projectID} />
              </div>
            </motion.div>
          )}
        </AnimatePresence>
      </div>
    </div>
  );
};

export default Dashboard;
