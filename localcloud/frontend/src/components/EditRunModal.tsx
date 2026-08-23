import { useState, useEffect } from "react";
import { createPortal } from "react-dom";
import { motion, AnimatePresence } from "framer-motion";
import { X, Save, Cpu, HardDrive } from "lucide-react";
import { UpdateProjectConfig } from "../../wailsjs/go/main/App";
import type { ProjectState } from "../types";
import { useT } from "../i18n";

interface EditRunModalProps {
  project: ProjectState;
  open: boolean;
  onClose: () => void;
  onSaved: () => void;
}

export function EditRunModal({ project, open, onClose, onSaved }: EditRunModalProps) {
  const t = useT();
  const [port, setPort] = useState(String(project.port));
  const [memoryMB, setMemoryMB] = useState(project.memoryLimitMB || 1024);
  const [cpuCores, setCpuCores] = useState(2);
  const [scriptName, setScriptName] = useState(project.scriptName || project.devCommand || "dev");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);


  const isRunning = project.status === "running";
  const parsedPort = parseInt(port, 10);

  const handleSave = async () => {
    setError("");
    if (isNaN(parsedPort) || parsedPort < 1025 || parsedPort > 65535) {
      setError(t.portRangeError);
      return;
    }
    setSaving(true);
    try {
      await UpdateProjectConfig(project.projectID, {
        projectPath: project.projectPath,
        runtime: project.runtime || "node",
        scriptName: scriptName.trim() || "dev",
        port: parsedPort,
        memoryMB,
        cpuCores,
      });
      onSaved();
      onClose();
    } catch (err) {
      setError(String(err));
    } finally {
      setSaving(false);
    }
  };

  // Rendered through a portal: the host card is a transformed (motion.div)
  // element, and a fixed child inside it would be trapped by that stacking
  // context instead of covering the whole app.
  return createPortal(
    <AnimatePresence>
      {open && (
        <motion.div
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          className="fixed inset-0 z-[55] flex items-center justify-center bg-bg/80 p-4 backdrop-blur-sm"
          onClick={(e) => e.target === e.currentTarget && onClose()}
        >
          <motion.div
            initial={{ opacity: 0, scale: 0.96, y: 12 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            exit={{ opacity: 0, scale: 0.96, y: 12 }}
            transition={{ duration: 0.18, ease: "easeOut" }}
            role="dialog"
            aria-modal="true"
            onKeyDown={(e) => e.key === "Enter" && !isRunning && !saving && handleSave()}
            className="w-full max-w-sm rounded-xl border border-line bg-surface p-5 shadow-xl"
          >
            <div className="mb-4 flex items-start justify-between">
              <div>
                <h2 className="text-sm font-bold text-fg">
                  {t.editProjectSettings}
                </h2>
                <p className="mt-0.5 truncate font-mono text-[10px] text-faint">
                  {project.name}
                </p>
              </div>
              <button
                onClick={onClose}
                aria-label="Close"
                className="cursor-pointer rounded-lg p-1.5 text-muted transition-colors hover:bg-line/40 hover:text-fg"
              >
                <X className="h-4 w-4" aria-hidden />
              </button>
            </div>

            {isRunning && (
              <p className="mb-3 rounded-lg border border-warn/30 bg-warn/10 px-3 py-2 font-mono text-[10px] text-warn-fg" role="alert">
                {t.stopBeforeEdit}
              </p>
            )}

            <div className="space-y-4">
              <label className="block">
                <span className="mb-1 block font-mono text-[10px] font-bold uppercase tracking-wider text-muted">
                  Script
                </span>
                <input
                  type="text"
                  value={scriptName}
                  onChange={(e) => setScriptName(e.target.value)}
                  disabled={isRunning}
                  aria-label="Dev script name"
                  className="w-full rounded-lg border border-line bg-bg px-3 py-2 font-mono text-xs text-fg outline-none transition-colors focus:border-accent disabled:opacity-50"
                />
              </label>

              <label className="block">
                <span className="mb-1 block font-mono text-[10px] font-bold uppercase tracking-wider text-muted">
                  Port
                </span>
                <input
                  type="number"
                  min={1025}
                  max={65535}
                  value={port}
                  onChange={(e) => setPort(e.target.value)}
                  disabled={isRunning}
                  aria-label="Port"
                  className="w-full rounded-lg border border-line bg-bg px-3 py-2 font-mono text-xs text-fg outline-none transition-colors focus:border-accent disabled:opacity-50"
                />
              </label>

              <div>
                <div className="mb-1 flex items-center justify-between">
                  <span className="flex items-center gap-1 font-mono text-[10px] font-bold uppercase tracking-wider text-muted">
                    <HardDrive className="h-3 w-3" aria-hidden /> Memori
                  </span>
                  <span className="font-mono text-xs font-bold text-accent">{memoryMB} MB</span>
                </div>
                <input
                  type="range"
                  min={128}
                  max={8192}
                  step={128}
                  value={memoryMB}
                  onChange={(e) => setMemoryMB(parseInt(e.target.value))}
                  disabled={isRunning}
                  aria-label="Memory limit in MB"
                  className="h-1.5 w-full cursor-pointer appearance-none rounded-lg bg-line accent-accent disabled:opacity-50"
                />
              </div>

              <div>
                <span className="mb-1 flex items-center gap-1 font-mono text-[10px] font-bold uppercase tracking-wider text-muted">
                  <Cpu className="h-3 w-3" aria-hidden /> Core CPU
                </span>
                <div className="flex gap-2">
                  {[1, 2, 4].map((cores) => (
                    <button
                      key={cores}
                      type="button"
                      onClick={() => setCpuCores(cores)}
                      disabled={isRunning}
                      aria-pressed={cpuCores === cores}
                      className={`flex-1 cursor-pointer rounded-lg border py-2 font-mono text-xs font-bold transition-all disabled:opacity-50 ${
                        cpuCores === cores
                          ? "border-accent/40 bg-accent/10 text-accent"
                          : "border-line bg-bg text-faint hover:border-line-strong"
                      }`}
                    >
                      {cores}
                    </button>
                  ))}
                </div>
              </div>
            </div>

            {error && (
              <p className="mt-3 break-words font-mono text-[10px] text-bad" role="alert">
                {error}
              </p>
            )}

            <div className="mt-5 flex gap-2">
              <button
                onClick={handleSave}
                disabled={saving || isRunning}
                className="flex flex-1 cursor-pointer items-center justify-center gap-2 rounded-xl border border-accent/20 bg-accent py-2.5 font-mono text-xs font-bold text-white transition-all hover:bg-accent-strong disabled:cursor-not-allowed disabled:opacity-50"
              >
                <Save className="h-3.5 w-3.5" aria-hidden />
                Simpan
              </button>
              <button
                onClick={onClose}
                className="cursor-pointer rounded-xl border border-line bg-transparent px-4 py-2.5 font-mono text-xs font-semibold text-muted transition-all hover:bg-line/40"
              >
                Batal
              </button>
            </div>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>,
    document.body
  );
}

export default EditRunModal;
