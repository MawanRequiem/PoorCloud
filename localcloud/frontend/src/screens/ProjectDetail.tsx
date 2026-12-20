import { useUnsavedNavigation } from "../lib/useUnsavedNavigation";
import React, { useEffect, useRef, useState } from "react";
import {
  ArrowLeft,
  Copy,
  Check,
  ExternalLink,
  Play,
  Square,
  Globe,
  QrCode,
  Sliders,
  Terminal,
  Activity,
  HardDrive,
  Cpu,
  Trash2,
  AlertTriangle,
  RefreshCw,
} from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { ResourceChart } from "../components/ResourceChart";
import { LogTerminal } from "../components/LogTerminal";
import { StatusDot } from "../components/StatusDot";
import { FrontendConnection } from "../components/FrontendConnection";
import { PublicationControls } from "../components/PublicationControls";
import { BrowserOpenURL } from "../../wailsjs/runtime/runtime";
import {
  UpdateProjectSettings,
  RemoveProject,
  RemoveProjectPublishingResources,
  ScanProject,
  ListConnections,
  BuildService,
  GetOperation,
  StartService,
  StartPreview,
  StopService,
} from "../../wailsjs/go/main/App";
import { useT } from "../i18n";
import type { ProjectState } from "../types";
import type { core } from "../../wailsjs/go/models";

interface ProjectDetailProps {
  project: ProjectState;
  sidebarOpen: boolean;
  onBack: () => void;
  onStart: (projectID: string) => void;
  onStop: (projectID: string) => void;
  onUpdated?: () => void;
}

type DetailTab = "overview" | "logs" | "settings";

export const ProjectDetail: React.FC<ProjectDetailProps> = ({
  project,
  sidebarOpen,
  onBack,
  onStart,
  onStop,
  onUpdated,
}) => {
  const t = useT();
  const [activeTab, setActiveTab] = useState<DetailTab>("overview");
  const [copied, setCopied] = useState(false);
  const [showQR, setShowQR] = useState(false);
  const [showFrontendModal, setShowFrontendModal] = useState(false);
  const [previewAction, setPreviewAction] = useState<string | null>(null);

  const isRunning = project.processStatus === "running" || project.status === "running";
  const isPartial = project.processStatus === "partial";
  const [serviceAction, setServiceAction] = useState<string | null>(null);
  const [serviceError, setServiceError] = useState("");
  const isStarting = project.processStatus === "starting" || project.status === "launching";
  const isStopping = project.processStatus === "stopping";

  const waitForOperation = async (operationID: string) => {
    const deadline = Date.now() + 10_000;
    for (;;) {
      const operation = await GetOperation(operationID);
      if (operation.status !== "running") return operation;
      if (Date.now() >= deadline) throw new Error("Build is still running; check Logs for progress.");
      await new Promise(resolve => setTimeout(resolve, 100));
    }
  };

  const tunnelStatus = project.tunnelStatus || "DISCONNECTED";
  const tunnelLabel =
    tunnelStatus === "CONNECTED"
      ? t.tunnelConnected
      : tunnelStatus === "CONNECTING"
        ? t.tunnelConnecting
        : tunnelStatus === "FAILED"
          ? t.tunnelFailed
          : t.tunnelDisconnected;

  const handleCopy = async () => {
    if (!project.tunnelURL) return;
    try {
      await navigator.clipboard.writeText(project.tunnelURL);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {}
  };

  const cpuLimitPct = Math.round((project.cpuCores || project.config?.run?.cpuCores || 1) * 100);

  // --- Project Settings State ---
  const [cfConnections, setCfConnections] = useState<core.ProviderConnection[]>([]);
  const hasServicePair = (project.config?.services?.length ?? 0) > 1;
  const settingsLocked = isRunning || isStarting || isStopping || project.processStatus === "partial" || (project.processStatus === "failed" && (project.services?.some(service => !!service.runID) ?? false));
  const [draftPort, setDraftPort] = useState(project.port || 3000);
  const [draftScript, setDraftScript] = useState(project.scriptName || "dev");
  const [draftRuntime, setDraftRuntime] = useState(project.runtime || "node");
  const [draftMem, setDraftMem] = useState(project.memoryLimitMB || 1024);
  const [draftCPU, setDraftCPU] = useState(project.cpuCores || 2);
  const [availableScripts, setAvailableScripts] = useState<string[]>([project.scriptName || "dev"]);

  // Publishing draft settings
  const [draftPubMode, setDraftPubMode] = useState<string>(
    project.config?.publishing?.mode || "off"
  );
  const [draftPubConn, setDraftPubConn] = useState<string>(
    project.config?.publishing?.connectionID || ""
  );
  const [draftPubHostname, setDraftPubHostname] = useState<string>(
    project.config?.publishing?.hostname || ""
  );

  // Health draft settings
  const [draftHealthPath, setDraftHealthPath] = useState<string>(
    project.config?.health?.path || "/"
  );
  const [draftHealthStatus, setDraftHealthStatus] = useState<number>(
    project.config?.health?.expectedStatus || 200
  );
  const [draftHealthStartup, setDraftHealthStartup] = useState<number>(
    project.config?.health?.startupSeconds || 45
  );

  const [settingsSaving, setSettingsSaving] = useState(false);
  const [settingsSuccess, setSettingsSuccess] = useState(false);
  const [settingsError, setSettingsError] = useState<string | null>(null);
  const [cleanupSaving, setCleanupSaving] = useState(false);
  const [cleanupError, setCleanupError] = useState<string | null>(null);

  // Load available Cloudflare connections
  useEffect(() => {
    ListConnections()
      .then((conns) => {
        const cfs = (conns || []).filter((c) => c.provider === "cloudflare");
        setCfConnections(cfs);
        if (cfs.length > 0 && !draftPubConn) {
          setDraftPubConn(cfs[0].connectionID);
        }
      })
      .catch(() => {});
  }, []);

  // Rescan scripts on mount / folder change
  useEffect(() => {
    if (project.projectPath) {
      ScanProject(project.projectPath)
        .then((res) => {
          if (res?.scripts) {
            const keys = Object.keys(res.scripts);
            if (keys.length > 0) setAvailableScripts(keys);
          }
        })
        .catch(() => {});
    }
  }, [project.projectPath]);

  const draftRevision = useRef(project.configRevision);
  const savedPending = useRef(false);
  const previousProject = useRef(project.projectID);
  const draftDirty = useRef(false);

  // Sync draft ONLY when project ID or revision changes (telemetry updates won't erase edits!)
  useEffect(() => {
    if (previousProject.current === project.projectID && draftDirty.current && !savedPending.current) return;
    previousProject.current = project.projectID;
    draftRevision.current = project.configRevision;
    savedPending.current = false;
    setDraftPort(project.port || 3000);
    setDraftScript(project.scriptName || "dev");
    setDraftRuntime(project.runtime || "node");
    setDraftMem(project.memoryLimitMB || 1024);
    setDraftCPU(project.cpuCores || 2);
    setDraftPubMode(project.config?.publishing?.mode || "off");
    setDraftPubConn(project.config?.publishing?.connectionID || "");
    setDraftPubHostname(project.config?.publishing?.hostname || "");
    setDraftHealthPath(project.config?.health?.path || "/");
    setDraftHealthStatus(project.config?.health?.expectedStatus || 200);
    setDraftHealthStartup(project.config?.health?.startupSeconds || 45);
  }, [project.projectID, project.configRevision]);

  const isSettingsDirty =
    draftPort !== (project.port || 3000) ||
    draftScript !== (project.scriptName || "dev") ||
    draftRuntime !== (project.runtime || "node") ||
    draftMem !== (project.memoryLimitMB || 1024) ||
    draftCPU !== (project.cpuCores || 2) ||
    draftPubMode !== (project.config?.publishing?.mode || "off") ||
    (draftPubMode === "named" && draftPubConn !== (project.config?.publishing?.connectionID || "")) ||
    (draftPubMode === "named" && draftPubHostname !== (project.config?.publishing?.hostname || "")) ||
    draftHealthPath !== (project.config?.health?.path || "/") ||
    draftHealthStatus !== (project.config?.health?.expectedStatus || 200) ||
    draftHealthStartup !== (project.config?.health?.startupSeconds || 45);

  useUnsavedNavigation(isSettingsDirty);
  draftDirty.current = isSettingsDirty;

  const handleDiscardSettings = () => {
    draftRevision.current = project.configRevision;
    setDraftPort(project.port || 3000);
    setDraftScript(project.scriptName || "dev");
    setDraftRuntime(project.runtime || "node");
    setDraftMem(project.memoryLimitMB || 1024);
    setDraftCPU(project.cpuCores || 2);
    setDraftPubMode(project.config?.publishing?.mode || "off");
    setDraftPubConn(project.config?.publishing?.connectionID || "");
    setDraftPubHostname(project.config?.publishing?.hostname || "");
    setDraftHealthPath(project.config?.health?.path || "/");
    setDraftHealthStatus(project.config?.health?.expectedStatus || 200);
    setDraftHealthStartup(project.config?.health?.startupSeconds || 45);
    setSettingsError(null);
  };

  const handleSaveSettings = async () => {
    setSettingsError(null);
    if (draftPort < 1025 || draftPort > 65535) {
      setSettingsError(t.portRangeError);
      return;
    }
    if (draftPubMode === "named" && !draftPubHostname.trim()) {
      setSettingsError("Custom domain hostname is required for named publishing mode.");
      return;
    }

    setSettingsSaving(true);
    try {
      const fullConfig = {
        ...project.config,
        run: hasServicePair ? project.config!.run : {
          ...project.config?.run,
          projectPath: project.projectPath,
          runtime: draftRuntime,
          scriptName: draftScript.trim(),
          port: draftPort,
          memoryMB: draftMem,
          cpuCores: draftCPU,
        },
        health: {
          path: draftHealthPath.trim() || "/",
          expectedStatus: draftHealthStatus || 200,
          startupSeconds: draftHealthStartup || 45,
        },
        publishing: {
          mode: draftPubMode,
          connectionID: draftPubMode === "named" ? draftPubConn : "",
          hostname: draftPubMode === "named" ? draftPubHostname.trim() : "",
          ownedTunnel: project.config?.publishing?.ownedTunnel ?? false,
          ownedDNS: project.config?.publishing?.ownedDNS ?? false,
          tunnelID: project.config?.publishing?.tunnelID,
          dnsRecordID: project.config?.publishing?.dnsRecordID,
          accountID: project.config?.publishing?.accountID,
          zoneID: project.config?.publishing?.zoneID,
        },
        frontend: project.config?.frontend,
      };

      await UpdateProjectSettings(project.projectID, fullConfig as any, draftRevision.current);
	      savedPending.current = true;
      setSettingsSuccess(true);
      setTimeout(() => setSettingsSuccess(false), 2000);
      onUpdated?.();
    } catch (err: any) {
      setSettingsError(err?.message || String(err));
    } finally {
      setSettingsSaving(false);
    }
  };

  const handleBack = () => {
    if (isSettingsDirty) {
      if (!confirm("You have unsaved changes in Project Settings. Discard changes and leave?")) {
        return;
      }
    }
    onBack();
  };

  const handleRemoveProject = async () => {
    if (
      !confirm(
        `Remove project "${project.name}" from LocalCloud? Local files on disk will NOT be deleted.`
      )
    ) {
      return;
    }
    try {
      await RemoveProject(project.projectID);
      onBack();
    } catch (err: any) {
      alert(`Failed to remove project: ${err?.message || String(err)}`);
    }
  };

  const hasOwnedPublishingResources = Boolean(
    project.config?.publishing?.ownedTunnel || project.config?.publishing?.ownedDNS,
  );

  const handleCleanupPublishing = async () => {
    if (!confirm("Delete the Cloudflare tunnel and DNS records created by LocalCloud for this project? This cannot be undone.")) {
      return;
    }
    setCleanupError(null);
    setCleanupSaving(true);
    try {
      await RemoveProjectPublishingResources(project.projectID);
      onUpdated?.();
    } catch (err: any) {
      setCleanupError(err?.message || String(err));
    } finally {
      setCleanupSaving(false);
    }
  };

  return (
    <div
      className={`flex-1 min-h-screen bg-bg text-fg transition-[margin] duration-200 ${
        sidebarOpen ? "ml-[220px]" : "ml-[56px]"
      }`}
    >
      {/* Header */}
      <div className="sticky top-0 z-10 flex items-center justify-between gap-4 border-b border-line bg-bg px-6 py-4">
        <div className="flex min-w-0 items-center gap-3">
          <button
            onClick={handleBack}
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
                · {isStarting ? t.starting : isStopping ? t.stopping : isRunning ? t.statusRunning : t.statusStopped}
              </span>
              <StatusDot status={tunnelStatus} label={tunnelLabel} showLabel={false} />
              <span className="text-muted">{tunnelLabel}</span>
            </div>
          </div>
        </div>

        {/* Action button */}
        {isStarting ? (
          <button
            disabled
            className="flex shrink-0 items-center justify-center gap-1.5 rounded-lg border border-accent/20 bg-accent/10 px-4 py-2 font-mono text-xs font-bold text-accent opacity-75 cursor-not-allowed"
          >
            <span className="h-3 w-3 border-2 border-accent border-t-transparent rounded-full animate-spin" />
            {t.starting}
          </button>
        ) : isStopping ? (
          <button
            disabled
            className="flex shrink-0 items-center justify-center gap-1.5 rounded-lg border border-bad/20 bg-bad/10 px-4 py-2 font-mono text-xs font-bold text-bad-fg opacity-75 cursor-not-allowed"
          >
            <span className="h-3 w-3 border-2 border-bad border-t-transparent rounded-full animate-spin" />
            {t.stopping}
          </button>
        ) : isRunning || isPartial ? (
          <button
            onClick={() => onStop(project.projectID)}
            className="flex shrink-0 cursor-pointer items-center justify-center gap-1.5 rounded-lg border border-bad/20 bg-bad/10 px-4 py-2 font-mono text-xs font-bold text-bad-fg transition-all hover:bg-bad/20"
          >
            <Square className="h-3 w-3 fill-current" aria-hidden />
            STOP
          </button>
        ) : (
          <button
            onClick={() => onStart(project.projectID)}
            className="flex shrink-0 cursor-pointer items-center justify-center gap-1.5 rounded-lg border border-ok/20 bg-ok/10 px-4 py-2 font-mono text-xs font-bold text-ok-fg transition-all hover:bg-ok/20"
          >
            <Play className="h-3 w-3 fill-current" aria-hidden />
            Start locally
          </button>
        )}
      </div>

      <PublicationControls key={project.projectID} project={project} onUpdated={onUpdated} />

      {/* Tabs Navigation */}
      <div className="px-6 pt-4 border-b border-line flex gap-2">
        <button
          onClick={() => setActiveTab("overview")}
          className={`flex items-center gap-1.5 px-4 py-2.5 text-xs font-semibold font-mono border-b-2 transition-colors cursor-pointer ${
            activeTab === "overview"
              ? "border-accent text-accent font-bold"
              : "border-transparent text-muted hover:text-fg"
          }`}
        >
          <Activity className="h-3.5 w-3.5" />
          Overview
        </button>
        <button
          onClick={() => setActiveTab("logs")}
          className={`flex items-center gap-1.5 px-4 py-2.5 text-xs font-semibold font-mono border-b-2 transition-colors cursor-pointer ${
            activeTab === "logs"
              ? "border-accent text-accent font-bold"
              : "border-transparent text-muted hover:text-fg"
          }`}
        >
          <Terminal className="h-3.5 w-3.5" />
          Logs
        </button>
        <button
          onClick={() => setActiveTab("settings")}
          className={`flex items-center gap-1.5 px-4 py-2.5 text-xs font-semibold font-mono border-b-2 transition-colors cursor-pointer ${
            activeTab === "settings"
              ? "border-accent text-accent font-bold"
              : "border-transparent text-muted hover:text-fg"
          }`}
        >
          <Sliders className="h-3.5 w-3.5" />
          Settings
        </button>
      </div>

      {/* Main Tab Content */}
      <div className="p-6">
        {/* OVERVIEW TAB */}
        {activeTab === "overview" && (
          <div className="space-y-4 max-w-5xl mx-auto">
            {!!project.services?.length && (
              <section className="border border-line bg-surface p-4" aria-label="Application services">
                <h2 className="font-semibold text-sm">Services</h2>
                {serviceError && <p role="alert" className="mt-2 text-sm text-bad-fg">{serviceError}</p>}
                <ul className="mt-3 divide-y divide-line">
                  {project.services.map(service => {
                    const active = service.status === "running";
                    const backend = project.services?.find(item => item.role === "backend");
                    const configuredService = project.config?.services?.find(item => item.serviceID === service.serviceID);
                    const previewKind = configuredService?.previewKind;
                    const waitingForBackend = !previewKind && service.role === "frontend" && !!backend && (backend.status !== "running" || backend.health !== "healthy");
                    return <li key={service.serviceID} className="flex items-center justify-between gap-4 py-3">
                      <div className="min-w-0">
                        <p className="text-sm font-medium">{service.serviceID} <span className="font-normal text-muted">({service.role})</span></p>
                        <p className="text-xs text-muted">{service.status} · {service.health}{service.runtimeMode ? ` · ${service.runtimeMode}` : ""} · Port {service.port}</p>
                        {service.error && <p className="mt-1 text-xs text-bad-fg break-words">{service.error}</p>}
                      </div>
                      <div className="flex shrink-0 items-center gap-2">
                        {!!previewKind && (
                          <button type="button" disabled={!!previewAction || isStopping}
                            className="border border-line px-3 py-1.5 text-xs disabled:opacity-50 hover:bg-surface-2"
                            onClick={async () => {
                              setPreviewAction(service.serviceID); setServiceError("");
                              try {
                                const operation = await BuildService(project.projectID, service.serviceID, project.configRevision);
                                const finished = await waitForOperation(operation.id);
                                if (finished.status === "failed") {
                                  setServiceError(previewKind === "static" && active
                                    ? `Static build failed; the previous preview remains active. ${finished.message}`
                                    : `Command build failed; the service remains stopped and logs are retained. ${finished.message}`);
                                }
                                onUpdated?.();
                              } catch (error) { setServiceError(String(error)); }
                              finally { setPreviewAction(null); }
                            }}>
                            {previewAction === service.serviceID ? "Building…" : "Build"}
                          </button>
                        )}
                        <button type="button" disabled={!!serviceAction || !!previewAction || isStarting || isStopping || !previewKind && project.processStatus === "stopped" || !active && waitingForBackend}
                          className="border border-line px-3 py-1.5 text-xs disabled:opacity-50 hover:bg-surface-2"
                          onClick={async () => {
                            setServiceAction(service.serviceID); setServiceError("");
                            try {
                              if (active) await StopService(project.projectID, service.serviceID);
                              else if (previewKind) await StartPreview(project.projectID, service.serviceID, project.configRevision);
                              else await StartService(project.projectID, service.serviceID);
                              onUpdated?.();
                            } catch (error) { setServiceError(String(error)); }
                            finally { setServiceAction(null); }
                          }}>
                          {serviceAction === service.serviceID ? "Working…" : `${active ? "Stop" : previewKind ? "Preview" : "Start"} ${service.serviceID}`}
                        </button>
                      </div>
                    </li>;
                  })}
                </ul>
                {project.gatewayURL && <a href={project.gatewayURL} onClick={event => {event.preventDefault(); BrowserOpenURL(project.gatewayURL!);}} className="text-sm underline underline-offset-4">Open local site</a>}
              </section>
            )}

            {project.needsAttention && (
              <div className="flex items-start gap-3 rounded-xl border border-warn/30 bg-warn/10 p-4 font-mono text-xs text-warn-fg" role="alert">
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
                <div>
                  <p className="font-bold">{t.projectNeedsAttention}</p>
                  <p className="mt-1 text-muted">{project.attentionReason || "Check the project folder and runtime before starting it."}</p>
                </div>
              </div>
            )}
            {!isRunning && !isPartial && !isStarting && !isStopping && (
              <div className="flex flex-col items-center justify-center rounded-xl border border-line bg-surface/40 py-10 text-center">
                <p className="max-w-sm font-mono text-xs text-muted">{t.startToSeeStats}</p>
                <button
                  onClick={() => onStart(project.projectID)}
                  className="mt-4 flex cursor-pointer items-center gap-2 rounded-lg border border-ok/20 bg-ok/10 px-5 py-2.5 font-mono text-xs font-bold text-ok-fg transition-all hover:bg-ok/20"
                >
                  <Play className="h-3.5 w-3.5 fill-current" aria-hidden />
                  START SERVER
                </button>
              </div>
            )}

            {/* URL + QR Card */}
            {isRunning && (
              <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
                <div className="rounded-xl border border-ok/30 bg-surface/60 p-5 lg:col-span-2">
                  <div className="flex items-center justify-between">
                    <span className="font-mono text-[9px] font-bold uppercase tracking-widest text-ok-fg">
                      {t.publicUrlLabel}
                    </span>
                    <span className="font-mono text-[10px] text-muted">
                      <a href={project.gatewayURL || `http://127.0.0.1:${project.port}`} onClick={(event) => { event.preventDefault(); BrowserOpenURL(project.gatewayURL || `http://127.0.0.1:${project.port}`); }} className="underline underline-offset-4">
                        Open local site
                      </a>
                    </span>
                  </div>

                  <div className="mt-2 break-all">
                    {project.tunnelURL ? (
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
                    ) : (
                      <div className="space-y-2">
                        <span className="font-mono text-muted text-sm italic block">
                          {project.config?.publishing?.mode === "off"
                            ? "Local-only mode: no public tunnel published."
                            : "Establishing tunnel connection…"}
                        </span>
                        {project.config?.publishing?.mode === "off" && (
                          <button
                            type="button"
                            onClick={() => setActiveTab("settings")}
                            className="inline-flex items-center gap-1.5 rounded-lg border border-accent/40 bg-accent/10 px-3 py-1.5 text-xs font-semibold text-accent hover:bg-accent/20 transition-colors cursor-pointer"
                          >
                            <Sliders className="h-3.5 w-3.5" />
                            Configure Publishing
                          </button>
                        )}
                      </div>
                    )}
                  </div>

                  <div className="mt-4 flex flex-wrap gap-2">
                    {project.tunnelURL && (
                      <>
                        <button
                          onClick={handleCopy}
                          aria-label={copied ? t.copied : t.copy}
                          className="flex cursor-pointer items-center gap-1.5 rounded-lg border border-line bg-bg px-3 py-2 font-mono text-xs font-semibold text-muted transition-all hover:border-line-strong hover:text-fg"
                        >
                          {copied ? <Check className="h-3.5 w-3.5 text-ok-fg" /> : <Copy className="h-3.5 w-3.5" />}
                          {copied ? t.copied : t.copy}
                        </button>
                        <button
                          onClick={() => BrowserOpenURL(project.tunnelURL)}
                          className="flex cursor-pointer items-center gap-1.5 rounded-lg bg-accent px-3 py-2 font-mono text-xs font-semibold text-white transition-all hover:bg-accent-strong"
                        >
                          <ExternalLink className="h-3.5 w-3.5" />
                          {t.open}
                        </button>
                        <button
                          onClick={() => setShowQR(!showQR)}
                          className="flex cursor-pointer items-center gap-1.5 rounded-lg border border-line bg-bg px-3 py-2 font-mono text-xs font-semibold text-muted transition-all hover:border-line-strong hover:text-fg"
                        >
                          <QrCode className="h-3.5 w-3.5" />
                          Share QR
                        </button>
                      </>
                    )}

                    <button
                      onClick={() => setShowFrontendModal(true)}
                      aria-label={project.config?.frontend ? t.frontendManage : t.connectFrontend}
                      className="flex cursor-pointer items-center gap-1.5 rounded-lg border border-accent/30 bg-accent/10 px-3 py-2 font-mono text-xs font-semibold text-accent transition-all hover:bg-accent/20"
                    >
                      <Globe className="h-3.5 w-3.5" />
                      {project.config?.frontend ? t.frontendManage : t.connectFrontend}
                    </button>
                  </div>

                  {project.config?.frontend && (
                    <div className="mt-3 flex flex-wrap items-center gap-2 rounded-lg border border-line bg-bg/50 px-3 py-1.5 font-mono text-xs">
                      <span className="text-muted">Vercel:</span>
                      <span className="font-semibold text-fg">{project.config.frontend.projectID}</span>
                      <span className="text-faint">({project.config.frontend.target})</span>
                      <span className="text-muted">Env:</span>
                      <span className="text-accent">{project.config.frontend.envKey}</span>
                      {project.frontendStatus && (
                        <span className="rounded bg-line px-1.5 py-0.2 text-[10px] text-faint">
                          {project.frontendStatus}
                        </span>
                      )}
                    </div>
                  )}
                </div>

                {/* QR Code preview */}
                <div className="flex flex-col items-center justify-center rounded-xl border border-line bg-surface p-4">
                  {project.tunnelURL ? (
                    <>
                      <QRCodeSVG
                        value={project.tunnelURL}
                        size={120}
                        bgColor="#ffffff"
                        fgColor="#0b0f17"
                        level="L"
                        className="rounded-lg p-1 bg-white"
                      />
                      <span className="mt-2 font-mono text-[10px] text-muted">Scan to open on mobile</span>
                    </>
                  ) : (
                    <span className="font-mono text-xs text-faint">No public endpoint</span>
                  )}
                </div>
              </div>
            )}

            {/* Metadata Summary */}
            <div className="grid grid-cols-2 gap-x-6 gap-y-3 rounded-xl border border-line bg-surface/60 p-4 md:grid-cols-4 font-mono text-xs">
              <div>
                <p className="text-[9px] font-bold uppercase text-faint">{t.portLabel}</p>
                <p className="text-fg font-semibold">:{project.port}</p>
              </div>
              <div>
                <p className="text-[9px] font-bold uppercase text-faint">{t.devScript}</p>
                <p className="text-fg font-semibold">{project.scriptName || "dev"}</p>
              </div>
              <div>
                <p className="text-[9px] font-bold uppercase text-faint">{t.memoryLimit}</p>
                <p className="text-fg font-semibold">{project.memoryLimitMB || 1024} MB</p>
              </div>
              <div>
                <p className="text-[9px] font-bold uppercase text-faint">{t.cpuCores}</p>
                <p className="text-fg font-semibold">{project.cpuCores || 1} Cores</p>
              </div>
            </div>

            {/* Live Charts */}
            {isRunning && (
              <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                <ResourceChart
                  type="ram"
                  limit={project.memoryLimitMB || 1024}
                  projectID={project.projectID}
                  title={t.memoryChart}
                  limitLabel={t.limitLabelMb(project.memoryLimitMB || 1024)}
                />
                <ResourceChart
                  type="cpu"
                  limit={cpuLimitPct}
                  projectID={project.projectID}
                  title={t.cpuChart}
                  limitLabel={t.limitLabelPct(cpuLimitPct)}
                />
              </div>
            )}
          </div>
        )}

        {/* LOGS TAB */}
        {activeTab === "logs" && (
          <div className="h-[600px] flex flex-col max-w-5xl mx-auto">
            <LogTerminal projectID={project.projectID} />
          </div>
        )}

        {/* SETTINGS TAB */}
        {activeTab === "settings" && (
          <div className="space-y-6 max-w-3xl mx-auto font-mono text-xs">
            {settingsLocked && (
              <div className="flex items-center justify-between rounded-xl border border-warn/30 bg-warn/10 p-4 text-warn-fg">
                <div className="flex items-center gap-2">
                  <AlertTriangle className="h-4 w-4 shrink-0" />
                  <span>{t.stopBeforeEdit}</span>
                </div>
                <button
                  type="button"
                  onClick={() => onStop(project.projectID)}
                  className="rounded-lg bg-bad/20 border border-bad/30 px-3 py-1.5 text-bad-fg hover:bg-bad/30 font-bold"
                >
                  Stop and Edit
                </button>
              </div>
            )}

            {settingsError && (
              <div className="rounded-lg border border-bad/30 bg-bad/10 p-3 text-bad-fg">
                {settingsError}
              </div>
            )}

            {/* Section 1: Run Settings */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-4">
              <h3 className="font-bold text-fg uppercase text-xs">Run Configuration</h3>
              {hasServicePair && <p className="text-muted">This application has separate frontend and backend service settings. Their run configuration is preserved; editing individual services in this screen is not available yet.</p>}

              <div className="grid grid-cols-2 gap-4">
                <div>
                  <label className="block text-xs font-bold text-muted uppercase">Port</label>
                  <input
                    type="number"
                    disabled={settingsLocked || hasServicePair}
                    value={draftPort}
                    onChange={(e) => setDraftPort(Number(e.target.value))}
                    className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50"
                  />
                </div>
                <div>
                  <label className="block text-xs font-bold text-muted uppercase">Dev Script</label>
                  <select
                    disabled={settingsLocked || hasServicePair}
                    value={draftScript}
                    onChange={(e) => setDraftScript(e.target.value)}
                    className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50"
                  >
                    {availableScripts.map((s) => (
                      <option key={s} value={s}>
                        {s}
                      </option>
                    ))}
                  </select>
                </div>
              </div>

              <div className="grid grid-cols-2 gap-4">
                <div>
                  <label className="block text-xs font-bold text-muted uppercase">Runtime</label>
                  <select
                    disabled={settingsLocked || hasServicePair}
                    value={draftRuntime}
                    onChange={(e) => setDraftRuntime(e.target.value)}
                    className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50"
                  >
                    <option value="node">Node.js</option>
                    <option value="bun">Bun</option>
                  </select>
                </div>
                <div>
                  <label className="block text-xs font-bold text-muted uppercase">
                    Memory Limit (MB)
                  </label>
                  <input
                    type="number"
                    disabled={settingsLocked || hasServicePair}
                    value={draftMem}
                    onChange={(e) => setDraftMem(Number(e.target.value))}
                    className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50"
                  />
                </div>
              </div>

              <div>
                <label className="block text-xs font-bold text-muted uppercase">
                  CPU Cores Allocation ({draftCPU} cores)
                </label>
                <input
                  type="range"
                  min={0.25}
                  max={8}
                  step={0.25}
                  disabled={settingsLocked || hasServicePair}
                  value={draftCPU}
                  onChange={(e) => setDraftCPU(Number(e.target.value))}
                  className="mt-2 w-full accent-accent disabled:opacity-50"
                />
              </div>

            </div>

            {/* Section 2: Local Health Check */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-4">
              <h3 className="font-bold text-fg uppercase text-xs">Local Health Check</h3>
              <p className="text-xs text-muted">
                Configure health probe parameters to verify your local dev server before establishing tunnels and routing traffic.
              </p>

              <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
                <div>
                  <label className="block text-xs font-bold text-muted uppercase">Probe Path</label>
                  <input
                    type="text"
                    disabled={settingsLocked || hasServicePair}
                    value={draftHealthPath}
                    onChange={(e) => setDraftHealthPath(e.target.value)}
                    placeholder="/"
                    className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50 font-mono text-xs"
                  />
                </div>
                <div>
                  <label className="block text-xs font-bold text-muted uppercase">Expected HTTP Status</label>
                  <input
                    type="number"
                    disabled={settingsLocked || hasServicePair}
                    value={draftHealthStatus}
                    onChange={(e) => setDraftHealthStatus(Number(e.target.value))}
                    placeholder="200"
                    className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50 font-mono text-xs"
                  />
                </div>
                <div>
                  <label className="block text-xs font-bold text-muted uppercase">Startup Grace (Seconds)</label>
                  <input
                    type="number"
                    min={5}
                    max={300}
                    disabled={settingsLocked || hasServicePair}
                    value={draftHealthStartup}
                    onChange={(e) => setDraftHealthStartup(Number(e.target.value))}
                    placeholder="45"
                    className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50 font-mono text-xs"
                  />
                </div>
              </div>
            </div>

            {/* Section 3: Publishing & Remote Access */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-4">
              <h3 className="font-bold text-fg uppercase text-xs">Publishing & Remote Access</h3>
              <p className="text-xs text-muted">
                Choose how this service is published to the web. Named custom domains require an active Cloudflare connection.
              </p>

              <div>
                <label className="block text-xs font-bold text-muted uppercase">Publishing Mode</label>
                <select
                  disabled={settingsLocked}
                  aria-label="Publishing mode"
                  value={draftPubMode}
                  onChange={(e) => setDraftPubMode(e.target.value as "off" | "temporary" | "named")}
                  className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50 font-mono text-xs"
                >
                  <option value="off">Off (Local Only - 127.0.0.1)</option>
                  <option value="temporary">Temporary Public URL (trycloudflare.com)</option>
                  <option value="named">Named Custom Domain (Cloudflare Tunnel)</option>
                </select>
              </div>

              {draftPubMode === "named" && (
                <div className="space-y-3 pt-2 border-t border-line">
                  <div>
                    <label className="block text-xs font-bold text-muted uppercase">Cloudflare Connection</label>
                    {cfConnections.length > 0 ? (
                      <select
                        disabled={settingsLocked}
                        aria-label="Cloudflare connection"
                        value={draftPubConn}
                        onChange={(e) => setDraftPubConn(e.target.value)}
                        className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50 font-mono text-xs"
                      >
                        {cfConnections.map((c) => (
                          <option key={c.connectionID} value={c.connectionID}>
                            {c.displayName ? `${c.displayName} (${c.connectionID})` : c.connectionID}
                          </option>
                        ))}
                      </select>
                    ) : (
                      <p className="mt-1 text-xs text-bad-fg">
                        No Cloudflare connections found. Please add a Cloudflare API token in App Settings first.
                      </p>
                    )}
                  </div>

                  <div>
                    <label className="block text-xs font-bold text-muted uppercase">Custom Hostname</label>
                    <input
                      type="text"
                      disabled={settingsLocked}
                      value={draftPubHostname}
                      onChange={(e) => setDraftPubHostname(e.target.value)}
                      aria-label="Custom hostname"
                      placeholder="api.example.com"
                      className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50 font-mono text-xs"
                    />
                  </div>
                </div>
              )}

              {draftPubMode === "named" && <p className="text-sm text-muted">Saving verifies the domain and resolves its Cloudflare account. The token needs zone-read, DNS-edit and tunnel permissions.</p>}
              {draftPubMode === "temporary" && (
                <p className="text-xs text-muted italic">
                  A random trycloudflare.com URL will be automatically negotiated whenever the server starts.
                </p>
              )}
              {draftPubMode === "off" && (
                <p className="text-xs text-muted italic">
                  The service will bind only to localhost. No external traffic will reach your machine.
                </p>
              )}
            </div>

            {/* Section 4: Frontend Integrations */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-3">
              <h3 className="font-bold text-fg uppercase text-xs">Integrations</h3>
              <div className="flex items-center justify-between border-b border-line pb-3">
                <div>
                  <span className="font-bold text-fg">Vercel Frontend Connection</span>
                  <p className="text-xs text-muted">
                    {project.config?.frontend
                      ? `Linked to project ${project.config.frontend.projectID} (${project.config.frontend.target})`
                      : "Not currently linked to any Vercel deployment"}
                  </p>
                </div>
                <button
                  type="button"
                  onClick={() => setShowFrontendModal(true)}
                  className="rounded-lg border border-accent/30 bg-accent/10 px-3 py-1.5 text-accent hover:bg-accent/20 font-bold"
                >
                  {project.config?.frontend ? "Manage Connection" : "Connect Vercel"}
                </button>
              </div>
            </div>

            {/* Save Action Bar */}
            <div className="flex items-center justify-between p-4 rounded-xl border border-line bg-surface/70">
              <div>
                {settingsSuccess && (
                  <span className="flex items-center gap-1.5 text-ok-fg text-xs font-bold">
                    <Check className="h-4 w-4" /> Project settings saved successfully
                  </span>
                )}
                {settingsError && (
                  <span className="flex items-center gap-1.5 text-bad-fg text-xs font-bold">
                    <AlertTriangle className="h-4 w-4" /> {settingsError}
                  </span>
                )}
              </div>
              <div className="flex gap-2">
                <button
                  type="button"
                  disabled={!isSettingsDirty || settingsSaving || settingsLocked}
                  onClick={handleDiscardSettings}
                  className="rounded-lg border border-line px-4 py-2 text-muted hover:border-line-strong hover:text-fg disabled:opacity-40 cursor-pointer"
                >
                  Discard Changes
                </button>
                <button
                  type="button"
                  disabled={!isSettingsDirty || settingsSaving || settingsLocked}
                  onClick={handleSaveSettings}
                  className="rounded-lg bg-accent px-5 py-2 font-bold text-white hover:bg-accent-strong disabled:opacity-40 cursor-pointer"
                >
                  {settingsSaving ? "Saving…" : "Save Project Settings"}
                </button>
              </div>
            </div>

            {/* Danger Zone */}
            <div className="rounded-xl border border-bad/30 bg-bad/5 p-5 space-y-3">
              <h3 className="font-bold text-bad-fg uppercase text-xs">Danger Zone</h3>
              <p className="text-xs text-muted">
                Removing this project unlinks it from LocalCloud registry and frees up its port.
                Source code files on your hard drive are preserved and never deleted.
              </p>
              {cleanupError && (
                <div className="rounded-lg border border-bad/30 bg-bad/10 p-3 text-xs text-bad-fg" role="alert">
                  {cleanupError}
                </div>
              )}
              {hasOwnedPublishingResources && (
                <div className="border-t border-bad/20 pt-3">
                  <p className="text-xs text-muted">
                    LocalCloud owns the configured Cloudflare tunnel or DNS record. Stop the project before deleting those remote resources.
                  </p>
                  <button
                    type="button"
                    onClick={handleCleanupPublishing}
                    disabled={cleanupSaving || isRunning || isStarting || isStopping}
                    className="mt-2 flex items-center gap-1.5 rounded-lg border border-bad/30 bg-bad/10 px-4 py-2 text-bad-fg hover:bg-bad/20 disabled:opacity-40"
                  >
                    <Trash2 className="h-4 w-4" />
                    {cleanupSaving ? "Deleting Cloudflare resources…" : "Delete managed Cloudflare resources"}
                  </button>
                </div>
              )}
              <div className="pt-2">
                <button
                  type="button"
                  onClick={handleRemoveProject}
                  className="flex items-center gap-1.5 rounded-lg border border-bad/30 bg-bad/10 px-4 py-2 text-bad-fg hover:bg-bad/20 font-bold"
                >
                  <Trash2 className="h-4 w-4" />
                  Remove Project from LocalCloud
                </button>
              </div>
            </div>
          </div>
        )}
      </div>

      {/* Frontend Modal */}
      {showFrontendModal && (
        <FrontendConnection
          project={project}
          onClose={() => setShowFrontendModal(false)}
          onUpdated={() => onUpdated?.()}
        />
      )}
    </div>
  );
};

export default ProjectDetail;
