import { useState, useEffect, useRef } from "react";
import { Copy, ExternalLink, Play, Square, Trash2, AlertTriangle, Pencil, Check, ChevronRight, Globe, Monitor, LoaderCircle } from "lucide-react";

import { EventsOn, BrowserOpenURL } from "../../wailsjs/runtime/runtime";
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
  const [copyError, setCopyError] = useState(false);
  // nil = unknown (probe not reported yet)
  const [alive, setAlive] = useState<boolean | null>(null);
  const [copied, setCopied] = useState(false);
  const [showRemove, setShowRemove] = useState(false);
  const previousRunID = useRef(project.runID);

  useEffect(() => {
    const unsub2 = EventsOn("tunnel-status", (data: TunnelStatusEvent) => {
      if (data.projectID !== project.projectID) return;
      setTunnelData({ status: data.status, url: data.url || "", error: data.error || "" });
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

  useEffect(() => {
    if (previousRunID.current !== project.runID) {
      previousRunID.current = project.runID;
      setHasOOM(false);
    }
    setAlive(project.healthStatus === "healthy" ? true : project.healthStatus === "unhealthy" ? false : null);
  }, [project.runID, project.healthStatus]);

  useEffect(() => {
    setTunnelData(previous => ({
      status: project.tunnelStatus,
      url: project.tunnelURL,
      error: project.tunnelStatus === "FAILED" ? previous.error : "",
    }));
  }, [project.runID, project.tunnelStatus, project.tunnelURL]);

  const handleCopy = async () => {
    const url = tunnelData.url;
    if (!url) return;
    try {
      setCopyError(false);
      await navigator.clipboard.writeText(url);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch { setCopyError(true); }
  };

  const id = project.projectID;
  const name = project.name || t.untitled;
  const isStarting = project.processStatus === "starting" || project.status === "launching";
  const isStopping = project.processStatus === "stopping";
  const partial = project.processStatus === "partial";
  const isRunning = (project.status === "running" || project.processStatus === "running") && !isStopping;
  const active = isRunning || partial;
  const local = project.config?.publishing.mode === "off";
  const tunnelStatus = active && !local ? tunnelData.status : "DISCONNECTED";
  const connected = tunnelStatus === "CONNECTED";
  const failed = project.processStatus === "failed" || project.status === "error";
  const serverLabel = isStopping ? t.stopping : isStarting ? t.starting : partial ? t.statusPartial : failed ? t.statusError
    : !isRunning ? t.statusStopped : alive === null ? t.statusChecking : alive ? t.statusRunning : t.serverNoResponse;
  const tunnelLabel = local ? t.localOnly : connected ? t.tunnelConnected : tunnelStatus === "FAILED" ? t.tunnelFailed
    : ["REGISTERED", "CONNECTING", "RECONNECTING"].includes(tunnelStatus) ? t.tunnelConnecting : t.tunnelDisconnected;
  const iconButton = "grid size-10 shrink-0 place-items-center rounded-lg text-muted hover:bg-raised hover:text-fg";

  return (
    <article className={`relative flex min-w-0 flex-col gap-4 rounded-2xl border bg-surface p-4 text-[13px] motion-safe:transition-colors ${isSelected ? "border-accent/60" : "border-line hover:border-line-strong"}`}>
      <header className="flex flex-wrap items-center justify-between gap-2">
        <div className="min-w-0 flex-[1_1_8rem]">
          <h3>
            <button onClick={() => onSelect(id)} className="group flex max-w-full items-center gap-1 text-base font-semibold tracking-tight hover:text-accent after:absolute after:inset-0 after:rounded-2xl" title={name}>
              <span className="truncate">{name}</span><ChevronRight size={16} className="shrink-0 text-muted group-hover:text-accent" aria-hidden />
            </button>
          </h3>
          <div className="mt-1 flex flex-wrap items-center gap-x-2 text-xs text-muted">
            {project.framework && project.framework !== "unknown" && <span className="truncate">{project.framework}</span>}
            {project.port > 0 && <span>{t.portLabel} <span className="font-mono text-fg">{project.port}</span></span>}
          </div>
        </div>
        <span className={`flex items-center gap-2 text-xs font-medium ${partial || isStarting || isStopping ? "text-warn-fg" : failed || isRunning && alive === false ? "text-bad-fg" : isRunning && alive ? "text-ok-fg" : "text-muted"}`}>
          <span className="size-2 rounded-full bg-current" />{serverLabel}
        </span>
      </header>
      <div className="flex min-h-11 items-center gap-2 rounded-lg border border-line bg-bg px-3 text-xs text-muted">
        {local ? <Monitor size={16} aria-hidden /> : <Globe size={16} className={`shrink-0 ${connected ? "text-ok-fg" : ""}`} aria-hidden />}
        {connected && tunnelData.url ? <>
          <span title={tunnelData.url} className="min-w-0 flex-1 truncate font-mono text-fg"><span className="sr-only">{tunnelLabel}: </span>{tunnelData.url}</span>
          <div className="relative -mr-2 flex">
            <button onClick={handleCopy} title={copied ? t.copied : t.copy} aria-label={`${copied ? t.copied : t.copy} ${t.publicUrlLabel}`} className={iconButton}>
              {copied ? <Check size={16} className="text-ok-fg" /> : <Copy size={16} />}
            </button>
            <button onClick={() => BrowserOpenURL(tunnelData.url)} title={t.open} aria-label={`${t.open} ${t.publicUrlLabel}`} className={iconButton}><ExternalLink size={16} /></button>
          </div>
        </> : <span className={tunnelStatus === "FAILED" ? "text-bad-fg" : ""}>{tunnelLabel}</span>}
      </div>
      {isRunning && (
        <div className="flex flex-wrap gap-4 text-xs">
          {project.ramAvailable !== false && Number.isFinite(project.ramMB) && <div className="flex-[1.6_1_8rem]">
            <div className="flex flex-wrap justify-between gap-1"><span className="text-muted">RAM</span><span className="font-mono">{project.ramMB}{project.memoryLimitMB > 0 && ` / ${project.memoryLimitMB}`} MB</span></div>
            {project.memoryLimitMB > 0 && <progress aria-label="RAM" className="mt-2 block h-1 w-full accent-accent" value={project.ramMB} max={project.memoryLimitMB} />}
          </div>}
          {project.cpuAvailable !== false && Number.isFinite(project.cpuPercent) && <div className="flex-[1_1_5rem]">
            <div className="flex justify-between gap-1"><span className="text-muted">CPU</span><span className="font-mono">{project.cpuPercent.toFixed(0)}%</span></div>
            <progress aria-label="CPU" className="mt-2 block h-1 w-full accent-accent" value={project.cpuPercent} max={100} />
          </div>}
          {project.limitsStatus && project.limitsStatus !== "pending" && <p className="basis-full text-xs text-muted">Limits: {project.limitsStatus}</p>}
        </div>
      )}
      <div role="status" aria-atomic="true" className="space-y-2 text-xs text-muted empty:hidden [overflow-wrap:anywhere]">
        {project.needsAttention && <p className="text-warn-fg"><AlertTriangle className="mr-1 inline" size={14} aria-hidden />{project.attentionReason || t.projectNeedsAttention}</p>}
        {hasOOM && <p className="text-bad-fg">{t.oomBody}</p>}
        {tunnelStatus === "FAILED" && tunnelData.error && <p className="text-bad-fg">{tunnelData.error}</p>}
        {connected && copyError && <p className="text-bad-fg">{t.copyFail}</p>}
        {project.config?.frontend?.autoSync && project.deployment && <p>Vercel · {project.deployment.status}{project.deployment.error && `: ${project.deployment.error}`}</p>}
        {feedback && (feedback.error || feedback.message || !isRunning) && <p className={feedback.error ? "text-bad-fg" : ""}>
          <span className="sr-only">{name}: </span>{feedback.error && `${t.statusError}: `}{feedback.message || t.recoveryRequested}
        </p>}
        {showRemove && <p className="text-bad-fg">{t.confirmRemoveHint}</p>}
      </div>
      <footer className="relative mt-auto flex flex-wrap items-center justify-between gap-2 border-t border-line pt-3">
        <label className="flex h-10 cursor-pointer items-center gap-2 font-medium">
          <input type="checkbox" checked={isSelected} className="size-4 accent-accent" aria-label={t.selectRecovery(name)} onChange={() => onToggleRecovery(id)} />
          {t.recoveryLabel}
        </label>
        <div className="flex flex-wrap items-center gap-1">
          <button disabled={isStarting || isStopping} onClick={() => active ? onStop(id) : onStart(id)}
            className={`inline-flex h-10 items-center justify-center gap-2 rounded-lg border border-line px-3 font-medium hover:border-line-strong disabled:opacity-60 ${active ? "hover:bg-bad/10 hover:text-bad-fg" : "bg-raised hover:text-accent"}`}>
            {isStarting || isStopping ? <LoaderCircle size={15} className="motion-safe:animate-spin" /> : active ? <Square size={12} className="fill-current" /> : <Play size={14} className="fill-current" />}
            {isStopping ? t.stopping : isStarting ? t.starting : active ? t.stopAction : t.startAction}
          </button>
          <button onClick={() => setEditing(true)} aria-label={`${t.editProjectSettings}: ${name}`} title={t.editProjectSettings} className={iconButton}><Pencil size={16} /></button>
          <button onClick={() => {
            if (showRemove) onRemove(id);
            else { setShowRemove(true); setTimeout(() => setShowRemove(false), 3000); }
          }} aria-label={`${showRemove ? t.confirmRemoveHint : t.removeProject}: ${name}`} title={showRemove ? t.confirmRemoveHint : t.removeProject}
            className={`${iconButton} hover:text-bad-fg ${showRemove ? "bg-bad/10 text-bad-fg" : ""}`}><Trash2 size={16} /></button>
        </div>
      </footer>
      <EditRunModal project={project} open={editing} onClose={() => setEditing(false)} onSaved={onUpdated} />
    </article>
  );
};

export default ProjectCard;
