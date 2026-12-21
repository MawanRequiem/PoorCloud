import React, { useEffect, useRef, useState } from "react";
import { ArrowLeft, Copy, Check, ExternalLink, Play, Square } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { animate, stagger } from "animejs";
import { ResourceChart } from "../components/ResourceChart";
import { LogTerminal } from "../components/LogTerminal";
import { StatusDot } from "../components/StatusDot";
import { BrowserOpenURL } from "../../wailsjs/runtime/runtime";
import { useT } from "../i18n";
import type { ProjectState } from "../types";

interface ProjectDetailProps {
  project: ProjectState;
  sidebarOpen: boolean;
  onBack: () => void;
  onStart: (projectID: string) => void;
  onStop: (projectID: string) => void;
}

export const ProjectDetail: React.FC<ProjectDetailProps> = ({
  project,
  sidebarOpen,
  onBack,
  onStart,
  onStop,
}) => {
  const t = useT();
  const [copied, setCopied] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const isRunning = project.status === "running";

  const tunnelStatus = isRunning
    ? project.tunnelStatus || "CONNECTING"
    : "DISCONNECTED";
  const tunnelLabel =
    tunnelStatus === "CONNECTED"
      ? t.tunnelConnected
      : tunnelStatus === "CONNECTING" || tunnelStatus === "RECONNECTING"
        ? t.tunnelConnecting
        : tunnelStatus === "FAILED"
          ? t.tunnelFailed
          : t.tunnelDisconnected;

  // Anime.js v4: staged entrance for every .detail-reveal block.
  useEffect(() => {
    if (!rootRef.current) return;
    const els = rootRef.current.querySelectorAll(".detail-reveal");
    if (!els.length) return;
    const anim = animate(els, {
      opacity: [0, 1],
      translateY: [14, 0],
      delay: stagger(70),
      duration: 450,
      ease: "outExpo",
    });
  }, []);

  const handleCopy = async () => {
    if (!project.tunnelURL) return;
    try {
      await navigator.clipboard.writeText(project.tunnelURL);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {}
  };

  const meta: [string, string][] = [
    [t.portLabel, `:${project.port}`],
    ...(project.scriptName ? [[t.devScript, project.scriptName] as [string, string]] : []),
    ...(project.runtime ? [[t.runtimeLabel, project.runtime] as [string, string]] : []),
    ...((project.memoryLimitMB ?? 0) > 0 ? [[t.memoryLimit, `${project.memoryLimitMB} MB`] as [string, string]] : []),
    [t.pathLabel, project.projectPath],
  ];

  return (
    <div
      ref={rootRef}
      className={`flex-1 min-h-screen bg-bg text-fg transition-[margin] duration-200 ${sidebarOpen ? "ml-[220px]" : "ml-[56px]"}`}
    >
      {/* Header */}
      <div className="sticky top-0 z-10 flex items-center justify-between gap-4 border-b border-line bg-bg/80 px-6 py-4 backdrop-blur-sm">
        <div className="flex min-w-0 items-center gap-3">
          <button
            onClick={onBack}
            aria-label={t.back}
            title={t.back}
            className="shrink-0 cursor-pointer rounded-lg border border-line bg-surface p-2 text-muted transition-all hover:border-line-strong hover:text-fg"
          >
            <ArrowLeft className="h-4 w-4" aria-hidden />
          </button>
          <div className="min-w-0">
            <h1 className="truncate text-lg font-bold tracking-tight">
              {project.name || t.untitled}
            </h1>
            <div className="mt-0.5 flex items-center gap-3 font-mono text-[9px] uppercase">
              {project.framework !== "unknown" && (
                <span className="rounded border border-accent/20 bg-accent/10 px-1.5 py-0.5 font-bold text-accent">
                  {project.framework}
                </span>
              )}
              <span className={isRunning ? "text-ok-fg" : "text-faint"}>
                · {isRunning ? t.statusRunning : t.statusStopped}
              </span>
              <StatusDot status={tunnelStatus} label={tunnelLabel} showLabel={false} />
              <span className="text-muted">{tunnelLabel}</span>
            </div>
          </div>
        </div>

        {isRunning ? (
          <button
            onClick={() => onStop(project.projectID)}
            className="flex shrink-0 cursor-pointer items-center justify-center gap-1.5 rounded-lg border border-bad/20 bg-bad/10 px-4 py-2 font-mono text-[11px] font-bold text-bad-fg transition-all hover:bg-bad/20"
          >
            <Square className="h-3 w-3 fill-current" aria-hidden />
            STOP
          </button>
        ) : (
          <button
            onClick={() => onStart(project.projectID)}
            className="flex shrink-0 cursor-pointer items-center justify-center gap-1.5 rounded-lg border border-ok/20 bg-ok/10 px-4 py-2 font-mono text-[11px] font-bold text-ok-fg transition-all hover:bg-ok/20"
          >
            <Play className="h-3 w-3 fill-current" aria-hidden />
            START
          </button>
        )}
      </div>

      <div className="space-y-4 p-6">
        {!isRunning && (
          <div className="detail-reveal flex flex-col items-center justify-center rounded-xl border border-line bg-surface/40 py-16 text-center">
            <p className="max-w-sm font-mono text-xs text-muted">{t.startToSeeStats}</p>
            <button
              onClick={() => onStart(project.projectID)}
              className="mt-4 flex cursor-pointer items-center gap-2 rounded-lg border border-ok/20 bg-ok/10 px-5 py-2.5 font-mono text-xs font-bold text-ok-fg transition-all hover:bg-ok/20"
            >
              <Play className="h-3.5 w-3.5 fill-current" aria-hidden />
              START
            </button>
          </div>
        )}

        {/* URL + QR */}
        {isRunning && project.tunnelURL && (
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
            <div className="detail-reveal rounded-xl border border-ok/30 bg-surface/60 p-5 lg:col-span-2">
              <span className="font-mono text-[9px] font-bold uppercase tracking-widest text-ok-fg">
                {t.publicUrlLabel}
              </span>
              <div className="mt-2 break-all">
                <a
                  onClick={(e) => {
                    e.preventDefault();
                    BrowserOpenURL(project.tunnelURL);
                  }}
                  href={project.tunnelURL}
                  className="cursor-pointer font-mono text-lg font-semibold text-fg underline-offset-4 hover:text-accent hover:underline"
                >
                  {project.tunnelURL}
                </a>
              </div>
              <div className="mt-4 flex gap-2">
                <button
                  onClick={handleCopy}
                  aria-label={copied ? t.copied : t.copy}
                  className="flex cursor-pointer items-center gap-1.5 rounded-lg border border-line bg-bg px-3 py-2 font-mono text-xs font-semibold text-muted transition-all hover:border-line-strong hover:text-fg"
                >
                  {copied ? <Check className="h-3.5 w-3.5 text-ok-fg" aria-hidden /> : <Copy className="h-3.5 w-3.5" aria-hidden />}
                  {copied ? t.copied : t.copy}
                </button>
                <button
                  onClick={() => BrowserOpenURL(project.tunnelURL)}
                  aria-label={`${t.open} ${project.tunnelURL}`}
                  className="flex cursor-pointer items-center gap-1.5 rounded-lg bg-accent px-3 py-2 font-mono text-xs font-semibold text-white transition-all hover:bg-accent-strong"
                >
                  <ExternalLink className="h-3.5 w-3.5" aria-hidden />
                  {t.open}
                </button>
              </div>
            </div>

            <div className="detail-reveal flex items-center justify-center rounded-xl border border-line bg-surface p-4">
              <QRCodeSVG
                value={project.tunnelURL}
                size={128}
                bgColor="#ffffff"
                fgColor="#0b0f17"
                level="L"
                aria-label={`QR code for ${project.tunnelURL}`}
                className="rounded-lg"
              />
            </div>
          </div>
        )}

        {/* Meta */}
        <div className="detail-reveal grid grid-cols-2 gap-x-8 gap-y-2 rounded-xl border border-line bg-surface/60 p-4 md:grid-cols-3">
          {meta.map(([k, v]) => (
            <div key={k} className="min-w-0">
              <p className="text-[9px] font-bold uppercase tracking-wider font-mono text-faint">{k}</p>
              <p className="truncate font-mono text-xs text-fg" title={v}>{v}</p>
            </div>
          ))}
        </div>

        {/* Charts */}
        {isRunning && (
          <div className="detail-reveal grid grid-cols-1 gap-4 md:grid-cols-2">
            <ResourceChart
              type="ram"
              limit={project.memoryLimitMB || 1024}
              projectID={project.projectID}
              title={t.memoryChart}
              limitLabel={t.limitLabelMb(project.memoryLimitMB || 1024)}
            />
            <ResourceChart
              type="cpu"
              limit={100}
              projectID={project.projectID}
              title={t.cpuChart}
              limitLabel={t.limitLabelPct(100)}
            />
          </div>
        )}

        {/* Terminal (stays dark by design) */}
        {isRunning && (
          <div className="detail-reveal h-[380px] flex">
            <LogTerminal projectID={project.projectID} />
          </div>
        )}
      </div>
    </div>
  );
};

export default ProjectDetail;
