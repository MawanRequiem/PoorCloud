import { useState, useEffect, useRef } from "react";
import { motion } from "framer-motion";
import { Copy, ExternalLink, Play, Square, Trash2, AlertTriangle, WifiOff, Pencil } from "lucide-react";

import { EventsOn, BrowserOpenURL } from "../../wailsjs/runtime/runtime";
import { StatusDot } from "./StatusDot";
import { EditRunModal } from "./EditRunModal";
import { useT } from "../i18n";
import type { ProjectState, TunnelStatusEvent, ProcessOOMEvent, ServerHealthEvent } from "../types";

interface ProjectCardProps {
  project: ProjectState;
  onStart: (projectID: string) => void;
  onStop: (projectID: string) => void;
  onRemove: (projectID: string) => void;
  onUpdated: () => void;
  isSelected?: boolean;
  onToggleRecovery: (id: string) => void;
  feedback?: { message: string; error: boolean };
  onSelect: (projectID: string) => void;
}

export const ProjectCard: React.FC<ProjectCardProps> = ({
  project,
  onStart,
  onStop,
  onRemove,
  onUpdated,
  isSelected = false,
  onToggleRecovery,
  feedback,
  onSelect,
}) => {
  const t = useT();
  const [editing, setEditing] = useState(false);


  const [tunnelData, setTunnelData] = useState({
    status: project.tunnelStatus,
    url: project.tunnelURL,
    error: "",
  });
  const [hasOOM, setHasOOM] = useState(false);
  const [hasTunnelError, setHasTunnelError] = useState(false);
  // nil = unknown (probe not reported yet)
  const [alive, setAlive] = useState<boolean | null>(null);
  const [copied, setCopied] = useState(false);
  const [showRemove, setShowRemove] = useState(false);
  const previousRunID = useRef(project.runID);

  useEffect(() => {
    const unsub2 = EventsOn("tunnel-status", (data: TunnelStatusEvent) => {
      if (data.projectID !== project.projectID) return;
      setTunnelData((previous) => ({
        status: data.status,
        url: data.url || previous.url,
        error: data.error || "",
      }));
      if (data.status === "FAILED") {
        setHasTunnelError(true);
      } else if (data.status === "CONNECTED" || data.status === "CONNECTING" || data.status === "RECONNECTING" || data.status === "DISCONNECTED") {
        setHasTunnelError(false);
      }
    });

    const unsub3 = EventsOn("process-oom", (data: ProcessOOMEvent) => {
      if (data.projectID !== project.projectID) return;
      setHasOOM(true);
    });

    const unsub4 = EventsOn("server-health", (data: ServerHealthEvent) => {
      if (data.projectID !== project.projectID) return;
      setAlive(data.alive);
    });

    return () => {

      unsub2();
      unsub3();
      unsub4();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [project.projectID]);

  // Keep the card aligned with the authoritative registry snapshot after a
  // stop/restart. Event handlers intentionally use functional state updates so
  // a later status event cannot restore an obsolete URL from a stale closure.
  useEffect(() => {
    const running = project.status === "running" || project.processStatus === "running";
    const runChanged = previousRunID.current !== project.runID;
    previousRunID.current = project.runID;
    if (runChanged) {
      setHasOOM(false);
      setHasTunnelError(false);
    }
    setTunnelData((previous) => ({
      status: project.tunnelStatus || (running && !runChanged ? previous.status : (running ? "CONNECTING" : "DISCONNECTED")),
      url: project.tunnelURL || (running && !runChanged ? previous.url : ""),
      error: running ? previous.error : "",
    }));
    if (!running) setAlive(null);
    if (project.tunnelStatus === "CONNECTED") setHasTunnelError(false);
  }, [project.runID, project.status, project.processStatus, project.tunnelStatus, project.tunnelURL]);

  const handleCopy = async () => {
    const url = tunnelData.url;
    if (!url) return;
    try {
      await navigator.clipboard.writeText(url);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {}
  };

  const handleOpen = () => {
    if (tunnelData.url) BrowserOpenURL(tunnelData.url);
  };

  const isStarting = project.processStatus === "starting" || project.status === "launching";
  const isStopping = project.processStatus === "stopping";
  const isRunning = (project.status === "running" || project.processStatus === "running") && !isStopping;
  // Truthful default: a started process is CONNECTING until an event proves otherwise.
  const tunnelStatus = isRunning
    ? tunnelData.status || "CONNECTING"
    : "DISCONNECTED";
  const tunnelLabel =
    tunnelStatus === "CONNECTED"
      ? t.tunnelConnected
      : tunnelStatus === "CONNECTING" || tunnelStatus === "RECONNECTING"
        ? t.tunnelConnecting
        : tunnelStatus === "FAILED"
          ? t.tunnelFailed
          : t.tunnelDisconnected;

  // Process indicator: alive per the port probe, not just "process exists".
  const serverLabel = !isRunning
    ? t.serverDown
    : alive === false
      ? t.serverNoResponse
      : t.serverUp;
  const serverDot = !isRunning
    ? "DISCONNECTED"
    : alive === false
      ? "CONNECTING" // amber: process up, port silent — distinct from tunnel failure
      : "CONNECTED";

  return (
    <motion.div
      layout
      initial={{ opacity: 0, scale: 0.95 }}
      animate={{ opacity: 1, scale: 1 }}
      exit={{ opacity: 0, scale: 0.95 }}
      onClick={() => onSelect(project.projectID)}
      className={`relative bg-surface border rounded-xl p-4 cursor-pointer transition-all ${
        isSelected
          ? "border-accent"
          : "border-line hover:border-line-strong"
      }`}
    >
      {/* Health Badges */}
      {(hasOOM || hasTunnelError || project.needsAttention) && (
        <div className="absolute top-2 right-2 flex gap-1">
          {project.needsAttention && (
            <span
              className="flex items-center gap-1 rounded-md border border-warn/30 bg-warn/10 px-1.5 py-0.5"
              title={project.attentionReason || t.projectNeedsAttention}
            >
              <AlertTriangle className="h-2.5 w-2.5 text-warn" />
              <span className="font-mono text-[8px] font-bold uppercase text-warn-fg">{t.projectNeedsAttention}</span>
            </span>
          )}
          {hasOOM && (
            <span className="flex items-center gap-1 bg-bad/10 border border-bad/30 rounded-md px-1.5 py-0.5">
              <AlertTriangle className="w-2.5 h-2.5 text-bad" />
              <span className="text-[8px] font-bold text-bad font-mono uppercase">OOM</span>
            </span>
          )}
          {hasTunnelError && (
            <span className="flex items-center gap-1 bg-warn/10 border border-warn/30 rounded-md px-1.5 py-0.5">
              <WifiOff className="w-2.5 h-2.5 text-warn" />
              <span className="text-[8px] font-bold text-warn font-mono uppercase">DISCONNECTED</span>
            </span>
          )}
        </div>
      )}

      {/* Header */}
      <div className="flex items-start justify-between mb-3">
        <div className="min-w-0 flex-1">
          <h3 className="text-sm font-bold text-fg truncate">
            {project.name || t.untitled}
          </h3>
          <div className="flex items-center flex-wrap gap-x-3 gap-y-1 mt-1.5">
            {project.framework !== "unknown" && (
              <span className="text-[9px] font-bold font-mono uppercase px-1.5 py-0.5 rounded bg-accent/10 text-accent border border-accent/20">
                {project.framework}
              </span>
            )}
            {/* Two honest indicators: process vs tunnel. */}
            <StatusDot
              status={serverDot}
              label={serverLabel}
              showLabel={false}
            />
            <StatusDot status={tunnelStatus} label={tunnelLabel} showLabel={false} />
            <span className="font-mono text-[9px] text-muted">
              {serverLabel} · {tunnelLabel}
            </span>
          </div>
          {tunnelStatus === "FAILED" && tunnelData.error && (
            <p className="mt-1 truncate text-[9px] font-mono text-bad-fg" title={tunnelData.error}>
              {tunnelData.error}
            </p>
          )}
        </div>
      </div>

      {/* Tunnel URL */}
      {tunnelData.url && (
        <div className="mb-3 bg-bg/50 border border-line rounded-lg px-2.5 py-1.5 flex items-center gap-2">
          <span className="text-[10px] font-mono text-muted truncate flex-1">
            {tunnelData.url}
          </span>
          <button onClick={(e) => { e.stopPropagation(); handleCopy(); }} className="shrink-0 cursor-pointer text-faint hover:text-fg transition-colors">
            <Copy className="w-3 h-3" />
          </button>
          <button onClick={(e) => { e.stopPropagation(); handleOpen(); }} className="shrink-0 cursor-pointer text-faint hover:text-accent transition-colors">
            <ExternalLink className="w-3 h-3" />
          </button>
        </div>
      )}

      {/* Mini Sparklines */}
      {isRunning && (
        <div className="grid grid-cols-2 gap-2 mb-3">
          <div className="rounded-lg bg-bg/50 px-2 py-1.5" aria-label={`Memory ${project.ramMB} MB of ${project.memoryLimitMB || 1024} MB`}>
            <div className="flex items-center justify-between font-mono text-[9px] text-muted">
              <span>RAM</span><span>{project.ramMB} / {project.memoryLimitMB || 1024} MB</span>
            </div>
            <div className="mt-1 h-1 overflow-hidden rounded-full bg-line">
              <div className="h-full rounded-full bg-accent transition-[width]" style={{ width: `${Math.min(100, Math.max(0, (project.ramMB / (project.memoryLimitMB || 1024)) * 100))}%` }} />
            </div>
          </div>
          <div className="rounded-lg bg-bg/50 px-2 py-1.5" aria-label={`CPU ${project.cpuPercent.toFixed(0)} percent`}>
            <div className="flex items-center justify-between font-mono text-[9px] text-muted">
              <span>CPU</span><span>{project.cpuPercent.toFixed(0)}%</span>
            </div>
            <div className="mt-1 h-1 overflow-hidden rounded-full bg-line">
              <div className="h-full rounded-full bg-ok transition-[width]" style={{ width: `${Math.min(100, Math.max(0, project.cpuPercent))}%` }} />
            </div>
          </div>
        </div>
      )}

      {/* Status bar */}
      <div className="flex items-center justify-between text-[9px] font-mono text-faint mb-3">
        <span>{t.portLabel} :{project.port}</span>
        <span className="text-accent">
          {isRunning ? `${project.ramMB}MB / ${project.cpuPercent.toFixed(0)}% CPU` : project.processStatus === "partial" ? "Partially running" : t.statusStopped}
        </span>
      </div>

      <label onClick={e => e.stopPropagation()} className="mb-2 flex min-h-10 cursor-pointer items-center gap-2 border-t border-line text-xs">
        <input type="checkbox" checked={isSelected} className="size-4 accent-accent"
          aria-label={t.selectRecovery(project.name || t.untitled)} onChange={() => onToggleRecovery(project.projectID)} />
        {t.recoveryLabel}
      </label>
      <div role="status" aria-atomic="true">
        {project.config?.frontend?.autoSync && project.deployment && (
          <p className="mb-2 text-xs [overflow-wrap:anywhere]">Vercel · {project.deployment.status}{project.deployment.error && `: ${project.deployment.error}`}</p>
        )}
        {feedback && (feedback.error || !isRunning) && <p className={`mb-3 text-xs [overflow-wrap:anywhere] ${feedback.error ? "text-bad-fg" : "text-muted"}`}>
          <span className="sr-only">{project.name}: </span>
          {feedback.error && `${t.statusError}: `}{feedback.message || t.recoveryRequested}
        </p>}
      </div>

      {/* Actions */}
      <div className="flex gap-2">
        {isStarting ? (
          <button
            disabled
            className="flex-1 flex items-center justify-center gap-1.5 py-2 bg-accent/10 border border-accent/20 rounded-lg text-[10px] font-bold font-mono text-accent opacity-75 cursor-not-allowed"
          >
            <span className="h-3 w-3 border-2 border-accent border-t-transparent rounded-full animate-spin" />
            {t.starting}
          </button>
        ) : isStopping ? (
          <button
            disabled
            className="flex-1 flex items-center justify-center gap-1.5 py-2 bg-bad/10 border border-bad/20 rounded-lg text-[10px] font-bold font-mono text-bad opacity-75 cursor-not-allowed"
          >
            <span className="h-3 w-3 border-2 border-bad border-t-transparent rounded-full animate-spin" />
            {t.stopping}
          </button>
        ) : isRunning || project.processStatus === "partial" ? (
          <button
            onClick={(e) => { e.stopPropagation(); onStop(project.projectID); setHasOOM(false); setHasTunnelError(false); }}
            className="flex-1 flex items-center justify-center gap-1.5 py-2 bg-bad/10 hover:bg-bad/20 border border-bad/20 rounded-lg text-[10px] font-bold font-mono text-bad transition-all cursor-pointer"
          >
            <Square className="w-3 h-3 fill-current" />
            STOP
          </button>
        ) : (
          <button
            onClick={(e) => { e.stopPropagation(); onStart(project.projectID); }}
            className="flex-1 flex items-center justify-center gap-1.5 py-2 bg-ok/10 hover:bg-ok/20 border border-ok/20 rounded-lg text-[10px] font-bold font-mono text-ok transition-all cursor-pointer"
          >
            <Play className="w-3 h-3 fill-current" />
            START
          </button>
        )}
        <button
          onClick={(e) => {
            e.stopPropagation();
            setEditing(true);
          }}
          aria-label={`Edit settings for ${project.name || "project"}`}
          title="Edit settings"
          className="min-w-[44px] cursor-pointer rounded-lg border border-line bg-transparent px-3 py-2 font-mono text-[10px] font-bold text-faint transition-all hover:border-line-strong hover:text-muted"
        >
          <Pencil className="h-3 w-3" aria-hidden />
        </button>
        <button
          onClick={(e) => {
            e.stopPropagation();
            if (showRemove) {
              onRemove(project.projectID);
            } else {
              setShowRemove(true);
              setTimeout(() => setShowRemove(false), 3000);
            }
          }}
          aria-label={showRemove ? `Confirm remove ${project.name || "project"}` : `Remove ${project.name || "project"}`}
          title={showRemove ? "Klik lagi untuk konfirmasi" : "Hapus proyek"}
          className={`min-w-[44px] cursor-pointer rounded-lg border px-3 py-2 font-mono text-[10px] font-bold transition-all ${
            showRemove
              ? "border-bad/40 bg-bad/20 text-bad"
              : "border-line bg-transparent text-faint hover:border-line-strong hover:text-muted"
          }`}
        >
          <Trash2 className="h-3 w-3" aria-hidden />
        </button>
      </div>

      <EditRunModal
        project={project}
        open={editing}
        onClose={() => setEditing(false)}
        onSaved={onUpdated}
      />
    </motion.div>
  );
};

export default ProjectCard;
