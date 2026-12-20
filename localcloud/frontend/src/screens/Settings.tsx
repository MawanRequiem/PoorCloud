import { useUnsavedNavigation } from "../lib/useUnsavedNavigation";
import React, { useState, useEffect } from "react";
import {
  ArrowLeft,
  Sun,
  Moon,
  Monitor,
  Bell,
  HardDrive,
  Cpu,
  Globe,
  Key,
  Terminal,
  RefreshCw,
  Download,
  Trash2,
  Check,
  AlertTriangle,
  ExternalLink,
  Plus,
  Shield,
  Layers,
} from "lucide-react";
import {
  GetSystemInfo,
  LoadConfig,
  SaveConfig,
  ListConnections,
  ConnectProvider,
  DisconnectProvider,
  InstallConnectorOperation,
  GetOperation,
  CancelOperation,
  DownloadBunPortable,
} from "../../wailsjs/go/main/App";
import { BrowserOpenURL } from "../../wailsjs/runtime/runtime";
import { useLang, useT } from "../i18n";
import { useTheme, type Theme } from "../theme";
import type { core } from "../../wailsjs/go/models";
import type { ProjectState } from "../types";

interface SettingsProps {
  sidebarOpen: boolean;
  onBack: () => void;
  projects?: ProjectState[];
}

type TabKey = "general" | "defaults" | "connections" | "diagnostics";

const APP_VERSION = "0.1.0-dev";
const REPO_URL = "https://github.com/MawanRequiem/PoorCloud";

export const Settings: React.FC<SettingsProps> = ({
  sidebarOpen,
  onBack,
  projects = [],
}) => {
  const t = useT();
  const { lang, setLang } = useLang();
  const { theme, setTheme, previewTheme } = useTheme();

  const [activeTab, setActiveTab] = useState<TabKey>("general");
  const [configReadError, setConfigReadError] = useState<string | null>(null);

  // --- General Section State ---
  const [persistedTheme, setPersistedTheme] = useState<Theme>(() => {
    return (localStorage.getItem("lc-theme") as Theme) || "system";
  });
  const [draftTheme, setDraftTheme] = useState<Theme>(persistedTheme);
  const [persistedLang, setPersistedLang] = useState<"id" | "en">(lang);
  const [draftLang, setDraftLang] = useState<"id" | "en">(lang);
  const [persistedNotifyTunnel, setPersistedNotifyTunnel] = useState<boolean>(
    () => localStorage.getItem("lc-notify-tunnel") !== "false"
  );
  const [draftNotifyTunnel, setDraftNotifyTunnel] = useState<boolean>(persistedNotifyTunnel);
  const [persistedNotifyCrash, setPersistedNotifyCrash] = useState<boolean>(
    () => localStorage.getItem("lc-notify-crash") !== "false"
  );
  const [draftNotifyCrash, setDraftNotifyCrash] = useState<boolean>(persistedNotifyCrash);

  const [generalSaving, setGeneralSaving] = useState(false);
  const [generalSuccess, setGeneralSuccess] = useState(false);

  const isGeneralDirty =
    draftTheme !== persistedTheme ||
    draftLang !== persistedLang ||
    draftNotifyTunnel !== persistedNotifyTunnel ||
    draftNotifyCrash !== persistedNotifyCrash;

  // Theme preview: preview without persisting to localStorage
  useEffect(() => {
    previewTheme(draftTheme);
    return () => {
      // Revert preview on unmount
      previewTheme(null);
    };
  }, [draftTheme, previewTheme]);

  const handleDiscardGeneral = () => {
    setDraftTheme(persistedTheme);
    setDraftLang(persistedLang);
    setDraftNotifyTunnel(persistedNotifyTunnel);
    setDraftNotifyCrash(persistedNotifyCrash);
    previewTheme(null);
  };

  const handleSaveGeneral = () => {
    setGeneralSaving(true);
    try {
      localStorage.setItem("lc-theme", draftTheme);
      localStorage.setItem("lc-lang", draftLang);
      localStorage.setItem("lc-notify-tunnel", String(draftNotifyTunnel));
      localStorage.setItem("lc-notify-crash", String(draftNotifyCrash));
      setTheme(draftTheme);
      setLang(draftLang);
      setPersistedTheme(draftTheme);
      setPersistedLang(draftLang);
      setPersistedNotifyTunnel(draftNotifyTunnel);
      setPersistedNotifyCrash(draftNotifyCrash);
      setGeneralSuccess(true);
      setTimeout(() => setGeneralSuccess(false), 2000);
    } finally {
      setGeneralSaving(false);
    }
  };

  // --- Defaults Section State ---
  const [systemRAM, setSystemRAM] = useState(4096);
  const [cpuMax, setCpuMax] = useState(4);
  const [persistedDefaultRuntime, setPersistedDefaultRuntime] = useState<string>("auto");
  const [draftDefaultRuntime, setDraftDefaultRuntime] = useState<string>("auto");
  const [persistedDefaultMem, setPersistedDefaultMem] = useState(1024);
  const [draftDefaultMem, setDraftDefaultMem] = useState(1024);
  const [persistedDefaultCPU, setPersistedDefaultCPU] = useState(2);
  const [draftDefaultCPU, setDraftDefaultCPU] = useState(2);

  const [defaultsSaving, setDefaultsSaving] = useState(false);
  const [defaultsSuccess, setDefaultsSuccess] = useState(false);
  const [defaultsError, setDefaultsError] = useState<string | null>(null);

  const isDefaultsDirty =
    draftDefaultRuntime !== persistedDefaultRuntime ||
    draftDefaultMem !== persistedDefaultMem ||
    draftDefaultCPU !== persistedDefaultCPU;

  const handleDiscardDefaults = () => {
    setDraftDefaultRuntime(persistedDefaultRuntime);
    setDraftDefaultMem(persistedDefaultMem);
    setDraftDefaultCPU(persistedDefaultCPU);
    setDefaultsError(null);
  };

  const handleSaveDefaults = async () => {
    setDefaultsError(null);
    if (draftDefaultMem < 256 || draftDefaultMem > systemRAM) {
      setDefaultsError(`Memory limit must be between 256 MB and ${systemRAM} MB.`);
      return;
    }
    if (draftDefaultCPU < 0.25 || draftDefaultCPU > cpuMax) {
      setDefaultsError(`CPU limit must be between 0.25 and ${cpuMax} cores.`);
      return;
    }

    setDefaultsSaving(true);
    try {
      if (configReadError) {
        throw new Error("Cannot save defaults while configuration is unreadable: " + configReadError);
      }
      const current = await LoadConfig();
      const prevDefaults = (current?.defaultRunConfig ?? {}) as any;
      await SaveConfig({
        ...current,
        defaultRunConfig: {
          scriptName: prevDefaults.scriptName ?? "",
          port: prevDefaults.port ?? 3000,
          memoryMB: draftDefaultMem,
          cpuCores: draftDefaultCPU,
          vercelSync: prevDefaults.vercelSync ?? false,
          vercelEnvKey: prevDefaults.vercelEnvKey ?? "NEXT_PUBLIC_API_URL",
          tunnelMode: prevDefaults.tunnelMode ?? "ephemeral",
        },
      } as any);
      // Update localStorage and persisted state only after successful backend save
      localStorage.setItem("lc-default-runtime", draftDefaultRuntime);
      setPersistedDefaultRuntime(draftDefaultRuntime);
      setPersistedDefaultMem(draftDefaultMem);
      setPersistedDefaultCPU(draftDefaultCPU);
      setDefaultsSuccess(true);
      setTimeout(() => setDefaultsSuccess(false), 2000);
    } catch (err: any) {
      setDefaultsError(err?.message || String(err));
    } finally {
      setDefaultsSaving(false);
    }
  };

  // --- Connections Section State ---
  const [connections, setConnections] = useState<core.ProviderConnection[]>([]);
  const [connectionsLoading, setConnectionsLoading] = useState(false);
  const [showAddConn, setShowAddConn] = useState(false);
  const [newProvider, setNewProvider] = useState<"cloudflare" | "vercel">("vercel");
  const [newToken, setNewToken] = useState("");
  const [newStorageMode, setNewStorageMode] = useState<"secure" | "session">("secure");
  const [connError, setConnError] = useState<string | null>(null);
  const [connActionLoading, setConnActionLoading] = useState(false);

  const loadConnections = async () => {
    setConnectionsLoading(true);
    try {
      const list = await ListConnections();
      setConnections(list || []);
    } catch {
      // ignore
    } finally {
      setConnectionsLoading(false);
    }
  };

  const handleConnectProvider = async () => {
    setConnError(null);
    if (!newToken.trim()) {
      setConnError("Token cannot be empty");
      return;
    }
    setConnActionLoading(true);
    try {
      await ConnectProvider(newProvider, newToken.trim(), newStorageMode);
      setNewToken("");
      setShowAddConn(false);
      await loadConnections();
    } catch (err: any) {
      setConnError(err?.message || String(err));
    } finally {
      setConnActionLoading(false);
    }
  };

  const handleDisconnectProvider = async (connID: string) => {
    if (!confirm("Disconnect this provider credential?")) return;
    setConnActionLoading(true);
    try {
      await DisconnectProvider(connID);
      await loadConnections();
    } catch (err: any) {
      setConnError(err?.message || String(err));
    } finally {
      setConnActionLoading(false);
    }
  };

  // --- Diagnostics Section State ---
  const [sysInfo, setSysInfo] = useState<any>(null);
  const [cloudflaredPath, setCloudflaredPath] = useState("");
  const [cloudflaredDraftPath, setCloudflaredDraftPath] = useState("");
  const [installingCf, setInstallingCf] = useState(false);
  const [connectorOperation, setConnectorOperation] = useState(() => sessionStorage.getItem("poorcloud.connector-install") || "");
  const [installingBun, setInstallingBun] = useState(false);
  const [toolMsg, setToolMsg] = useState<{ text: string; ok: boolean } | null>(null);

  const loadDiagnostics = async () => {
    try {
      const info = await GetSystemInfo();
      setSysInfo(info);
      if (info?.totalRamMB) setSystemRAM(info.totalRamMB);
      if (info?.cpuCores) setCpuMax(info.cpuCores);

      try {
        const cfg = await LoadConfig();
        setConfigReadError(null);
        if (cfg?.cloudflaredPath) {
          setCloudflaredPath(cfg.cloudflaredPath);
          setCloudflaredDraftPath(cfg.cloudflaredPath);
        }
        if (cfg?.defaultRunConfig) {
          const d = cfg.defaultRunConfig;
          if (d.memoryMB) {
            setPersistedDefaultMem(d.memoryMB);
            setDraftDefaultMem(d.memoryMB);
          }
          if (d.cpuCores) {
            setPersistedDefaultCPU(d.cpuCores);
            setDraftDefaultCPU(d.cpuCores);
          }
        }
      } catch (cfgErr: any) {
        setConfigReadError(cfgErr?.message || String(cfgErr));
      }

      const savedRuntime = localStorage.getItem("lc-default-runtime") || "auto";
      setPersistedDefaultRuntime(savedRuntime);
      setDraftDefaultRuntime(savedRuntime);
    } catch {
      // ignore
    }
  };

  useEffect(() => {
    loadDiagnostics();
    loadConnections();
  }, []);

  const handleSaveCloudflaredOverride = async () => {
    try {
      if (configReadError) {
        throw new Error("Cannot save custom path while configuration is unreadable: " + configReadError);
      }
      const current = await LoadConfig();
      await SaveConfig({
        ...current,
        cloudflaredPath: cloudflaredDraftPath.trim(),
      } as any);
      setCloudflaredPath(cloudflaredDraftPath.trim());
      setToolMsg({ text: "Custom cloudflared path saved.", ok: true });
      setTimeout(() => setToolMsg(null), 3000);
    } catch (err: any) {
      setToolMsg({ text: err?.message || String(err), ok: false });
    }
  };

  const handleInstallCloudflared = async () => {
    setInstallingCf(true);
    setToolMsg(null);
    try {
      const operation = await InstallConnectorOperation();
      sessionStorage.setItem("poorcloud.connector-install", operation.id);
      setConnectorOperation(operation.id);
    } catch (err: any) {
      setToolMsg({ text: err?.message || String(err), ok: false });
    } finally {
      setInstallingCf(false);
    }
  };

  useEffect(() => {
    if (!connectorOperation) return;
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const operation = await GetOperation(connectorOperation);
        if (disposed) return;
        if (operation.status === "running") { timer = setTimeout(poll, 500); return; }
        setToolMsg({ text: operation.status === "succeeded" ? "cloudflared successfully installed." : operation.message || "Installation canceled.", ok: operation.status === "succeeded" });
        sessionStorage.removeItem("poorcloud.connector-install");
        setConnectorOperation("");
        await loadDiagnostics();
      } catch (err) {
        if (disposed) return;
        setToolMsg({ text: String(err), ok: false });
        sessionStorage.removeItem("poorcloud.connector-install");
        setConnectorOperation("");
      }
    };
    void poll();
    return () => { disposed = true; clearTimeout(timer); };
  }, [connectorOperation]);

  const handleInstallBun = async () => {
    setInstallingBun(true);
    setToolMsg(null);
    try {
      await DownloadBunPortable("");
      setToolMsg({ text: "Bun portable successfully downloaded.", ok: true });
      await loadDiagnostics();
    } catch (err: any) {
      setToolMsg({ text: err?.message || String(err), ok: false });
    } finally {
      setInstallingBun(false);
    }
  };

  const isDirty = isGeneralDirty || isDefaultsDirty;

  useUnsavedNavigation(isGeneralDirty || isDefaultsDirty);
  const handleBack = () => {
    if (isDirty) {
      if (!confirm("You have unsaved changes in Settings. Discard changes and leave?")) {
        return;
      }
    }
    previewTheme(null);
    onBack();
  };

  return (
    <div
      className={`flex-1 min-h-screen bg-bg text-fg transition-[margin] duration-200 ${
        sidebarOpen ? "ml-[220px]" : "ml-[56px]"
      }`}
    >
      {/* Top Header */}
      <div className="sticky top-0 z-10 flex items-center justify-between gap-4 border-b border-line bg-bg px-6 py-4">
        <div className="flex items-center gap-3">
          <button
            onClick={handleBack}
            aria-label={t.back}
            className="shrink-0 cursor-pointer rounded-lg border border-line bg-surface p-2 text-muted transition-all hover:border-line-strong hover:text-fg"
          >
            <ArrowLeft className="h-4 w-4" />
          </button>
          <div>
            <h1 className="text-lg font-bold tracking-tight">{t.settings}</h1>
            <p className="text-xs text-muted">Manage global configuration, credentials and diagnostics</p>
          </div>
        </div>
      </div>

      <div className="p-6 max-w-4xl mx-auto">
        {configReadError && (
          <div className="mb-6 rounded-xl border border-bad/30 bg-bad/10 p-4 font-mono text-xs text-bad-fg flex items-start gap-3">
            <AlertTriangle className="w-5 h-5 shrink-0 text-bad" />
            <div>
              <p className="font-bold">Configuration Read-Only Error</p>
              <p className="mt-1 opacity-90">{configReadError}</p>
              <p className="mt-1 text-[11px] opacity-75">Settings changes cannot be saved until configuration issues are resolved to avoid corrupting data.</p>
            </div>
          </div>
        )}
        {/* Sub-Navigation Tabs */}
        <div className="flex border-b border-line gap-2 mb-6">
          <button
            onClick={() => setActiveTab("general")}
            className={`cursor-pointer px-4 py-2.5 text-xs font-semibold font-mono border-b-2 transition-colors ${
              activeTab === "general"
                ? "border-accent text-accent font-bold"
                : "border-transparent text-muted hover:text-fg"
            }`}
          >
            {t.settingsGeneral}
          </button>
          <button
            onClick={() => setActiveTab("defaults")}
            className={`cursor-pointer px-4 py-2.5 text-xs font-semibold font-mono border-b-2 transition-colors ${
              activeTab === "defaults"
                ? "border-accent text-accent font-bold"
                : "border-transparent text-muted hover:text-fg"
            }`}
          >
            {t.settingsDefaults}
          </button>
          <button
            onClick={() => setActiveTab("connections")}
            className={`cursor-pointer px-4 py-2.5 text-xs font-semibold font-mono border-b-2 transition-colors ${
              activeTab === "connections"
                ? "border-accent text-accent font-bold"
                : "border-transparent text-muted hover:text-fg"
            }`}
          >
            {t.settingsConnections}
          </button>
          <button
            onClick={() => setActiveTab("diagnostics")}
            className={`cursor-pointer px-4 py-2.5 text-xs font-semibold font-mono border-b-2 transition-colors ${
              activeTab === "diagnostics"
                ? "border-accent text-accent font-bold"
                : "border-transparent text-muted hover:text-fg"
            }`}
          >
            {t.settingsDiagnostics}
          </button>
        </div>

        {/* TAB 1: GENERAL */}
        {activeTab === "general" && (
          <div className="space-y-6">
            <div>
              <h2 className="text-sm font-bold text-fg">{t.settingsGeneral}</h2>
              <p className="text-xs text-muted mt-0.5">{t.generalSectionDesc}</p>
            </div>

            {/* Appearance / Theme */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-4">
              <label className="block text-xs font-bold font-mono uppercase text-muted">
                {t.theme}
              </label>
              <div className="grid grid-cols-3 gap-3">
                {[
                  { key: "system", label: t.themeSystem, icon: Monitor },
                  { key: "light", label: t.themeLight, icon: Sun },
                  { key: "dark", label: t.themeDark, icon: Moon },
                ].map(({ key, label, icon: Icon }) => (
                  <button
                    key={key}
                    type="button"
                    onClick={() => setDraftTheme(key as Theme)}
                    className={`flex items-center justify-center gap-2 rounded-lg border p-3 font-mono text-xs cursor-pointer transition-all ${
                      draftTheme === key
                        ? "border-accent bg-accent/10 text-accent font-bold"
                        : "border-line bg-bg text-muted hover:border-line-strong hover:text-fg"
                    }`}
                  >
                    <Icon className="h-4 w-4" />
                    {label}
                  </button>
                ))}
              </div>
            </div>

            {/* Language */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-4">
              <label className="block text-xs font-bold font-mono uppercase text-muted">
                Language / Bahasa
              </label>
              <div className="grid grid-cols-2 gap-3">
                {[
                  { key: "en", label: "English" },
                  { key: "id", label: "Bahasa Indonesia" },
                ].map(({ key, label }) => (
                  <button
                    key={key}
                    type="button"
                    onClick={() => setDraftLang(key as "en" | "id")}
                    className={`flex items-center justify-center gap-2 rounded-lg border p-3 font-mono text-xs cursor-pointer transition-all ${
                      draftLang === key
                        ? "border-accent bg-accent/10 text-accent font-bold"
                        : "border-line bg-bg text-muted hover:border-line-strong hover:text-fg"
                    }`}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>

            {/* Notifications */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-3">
              <div>
                <label className="block text-xs font-bold font-mono uppercase text-muted">
                  {t.notifications}
                </label>
                <p className="text-[11px] text-faint mt-1 font-mono">{t.toastNotice}</p>
              </div>
              <div className="space-y-2 pt-2">
                <label className="flex items-center gap-3 text-xs font-mono text-fg cursor-pointer">
                  <input
                    type="checkbox"
                    checked={draftNotifyTunnel}
                    onChange={(e) => setDraftNotifyTunnel(e.target.checked)}
                    className="rounded border-line bg-bg text-accent focus:ring-accent"
                  />
                  {t.notifyTunnel}
                </label>
                <label className="flex items-center gap-3 text-xs font-mono text-fg cursor-pointer">
                  <input
                    type="checkbox"
                    checked={draftNotifyCrash}
                    onChange={(e) => setDraftNotifyCrash(e.target.checked)}
                    className="rounded border-line bg-bg text-accent focus:ring-accent"
                  />
                  {t.notifyCrash}
                </label>
              </div>
            </div>

            {/* General Actions */}
            <div className="flex items-center justify-between pt-2">
              <div className="flex items-center gap-2 text-xs font-mono">
                {generalSuccess && (
                  <span className="flex items-center gap-1 text-ok-fg">
                    <Check className="h-3.5 w-3.5" /> {t.saved}
                  </span>
                )}
              </div>
              <div className="flex gap-2">
                <button
                  type="button"
                  onClick={handleDiscardGeneral}
                  disabled={!isGeneralDirty || generalSaving}
                  className="rounded-lg border border-line px-4 py-2 font-mono text-xs text-muted hover:border-line-strong hover:text-fg disabled:opacity-40"
                >
                  {t.discardChanges}
                </button>
                <button
                  type="button"
                  onClick={handleSaveGeneral}
                  disabled={!isGeneralDirty || generalSaving}
                  className="rounded-lg bg-accent px-4 py-2 font-mono text-xs font-bold text-white hover:bg-accent-strong disabled:opacity-40"
                >
                  {generalSaving ? t.saving : t.saveChanges}
                </button>
              </div>
            </div>
          </div>
        )}

        {/* TAB 2: DEFAULTS */}
        {activeTab === "defaults" && (
          <div className="space-y-6">
            <div>
              <h2 className="text-sm font-bold text-fg">{t.settingsDefaults}</h2>
              <p className="text-xs text-muted mt-0.5">{t.defaultsSectionDesc}</p>
              <p className="mt-2 text-xs font-mono text-warn-fg bg-warn/10 border border-warn/20 rounded-lg p-3">
                {t.defaultsNote}
              </p>
            </div>

            {defaultsError && (
              <div className="rounded-lg border border-bad/30 bg-bad/10 p-3 text-xs text-bad-fg">
                {defaultsError}
              </div>
            )}

            {/* Runtime preference */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-4">
              <label className="block text-xs font-bold font-mono uppercase text-muted">
                {t.defaultRuntime}
              </label>
              <div className="grid grid-cols-3 gap-3">
                {[
                  { key: "auto", label: t.runtimeAuto },
                  { key: "node", label: "Node.js" },
                  { key: "bun", label: "Bun" },
                ].map(({ key, label }) => (
                  <button
                    key={key}
                    type="button"
                    onClick={() => setDraftDefaultRuntime(key)}
                    className={`flex items-center justify-center gap-2 rounded-lg border p-3 font-mono text-xs cursor-pointer transition-all ${
                      draftDefaultRuntime === key
                        ? "border-accent bg-accent/10 text-accent font-bold"
                        : "border-line bg-bg text-muted hover:border-line-strong hover:text-fg"
                    }`}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>

            {/* Memory Limit */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-3">
              <div className="flex justify-between items-center">
                <label className="text-xs font-bold font-mono uppercase text-muted flex items-center gap-2">
                  <HardDrive className="h-4 w-4" /> {t.memoryLimit}
                </label>
                <div className="flex items-center gap-1 font-mono text-xs">
                  <input
                    type="number"
                    value={draftDefaultMem}
                    min={256}
                    max={systemRAM}
                    step={128}
                    onChange={(e) => setDraftDefaultMem(Number(e.target.value))}
                    className="w-20 rounded border border-line bg-bg px-2 py-1 text-right text-fg focus:border-accent focus:outline-none"
                  />
                  <span className="text-muted">MB</span>
                </div>
              </div>
              <input
                type="range"
                min={256}
                max={systemRAM}
                step={128}
                value={draftDefaultMem}
                onChange={(e) => setDraftDefaultMem(Number(e.target.value))}
                className="w-full accent-accent"
              />
              <div className="flex justify-between text-[10px] font-mono text-faint">
                <span>256 MB</span>
                <span>Max: {systemRAM} MB</span>
              </div>
            </div>

            {/* CPU Cores */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-3">
              <div className="flex justify-between items-center">
                <label className="text-xs font-bold font-mono uppercase text-muted flex items-center gap-2">
                  <Cpu className="h-4 w-4" /> {t.cpuCores}
                </label>
                <div className="flex items-center gap-1 font-mono text-xs">
                  <input
                    type="number"
                    value={draftDefaultCPU}
                    min={0.25}
                    max={cpuMax}
                    step={0.25}
                    onChange={(e) => setDraftDefaultCPU(Number(e.target.value))}
                    className="w-20 rounded border border-line bg-bg px-2 py-1 text-right text-fg focus:border-accent focus:outline-none"
                  />
                  <span className="text-muted">Cores</span>
                </div>
              </div>
              <input
                type="range"
                min={0.25}
                max={cpuMax}
                step={0.25}
                value={draftDefaultCPU}
                onChange={(e) => setDraftDefaultCPU(Number(e.target.value))}
                className="w-full accent-accent"
              />
              <div className="flex justify-between text-[10px] font-mono text-faint">
                <span>0.25</span>
                <span>Max: {cpuMax} Cores</span>
              </div>
            </div>

            {/* Defaults Actions */}
            <div className="flex items-center justify-between pt-2">
              <div className="flex items-center gap-2 text-xs font-mono">
                {defaultsSuccess && (
                  <span className="flex items-center gap-1 text-ok-fg">
                    <Check className="h-3.5 w-3.5" /> {t.saved}
                  </span>
                )}
              </div>
              <div className="flex gap-2">
                <button
                  type="button"
                  onClick={handleDiscardDefaults}
                  disabled={!isDefaultsDirty || defaultsSaving}
                  className="rounded-lg border border-line px-4 py-2 font-mono text-xs text-muted hover:border-line-strong hover:text-fg disabled:opacity-40"
                >
                  {t.discardChanges}
                </button>
                <button
                  type="button"
                  onClick={handleSaveDefaults}
                  disabled={!isDefaultsDirty || defaultsSaving}
                  className="rounded-lg bg-accent px-4 py-2 font-mono text-xs font-bold text-white hover:bg-accent-strong disabled:opacity-40"
                >
                  {defaultsSaving ? t.saving : t.saveChanges}
                </button>
              </div>
            </div>
          </div>
        )}

        {/* TAB 3: CONNECTIONS */}
        {activeTab === "connections" && (
          <div className="space-y-6">
            <div className="flex items-center justify-between">
              <div>
                <h2 className="text-sm font-bold text-fg">{t.settingsConnections}</h2>
                <p className="text-xs text-muted mt-0.5">{t.connectionsSectionDesc}</p>
              </div>
              <button
                type="button"
                onClick={() => setShowAddConn(!showAddConn)}
                className="flex items-center gap-1.5 rounded-lg bg-accent px-3 py-2 font-mono text-xs font-bold text-white hover:bg-accent-strong"
              >
                <Plus className="h-3.5 w-3.5" />
                {t.connectProvider}
              </button>
            </div>

            {connError && (
              <div className="rounded-lg border border-bad/30 bg-bad/10 p-3 text-xs text-bad-fg">
                {connError}
              </div>
            )}

            {/* Add Connection Form */}
            {showAddConn && (
              <div className="rounded-xl border border-line bg-surface p-5 space-y-4">
                <h3 className="text-xs font-bold font-mono uppercase text-fg">New Provider Connection</h3>
                <div className="grid grid-cols-2 gap-3">
                  <div>
                    <label className="block text-[11px] font-bold text-muted font-mono uppercase">Provider</label>
                    <select
                      value={newProvider}
                      onChange={(e) => setNewProvider(e.target.value as any)}
                      className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 font-mono text-xs text-fg focus:border-accent focus:outline-none"
                    >
                      <option value="vercel">Vercel</option>
                      <option value="cloudflare">Cloudflare</option>
                    </select>
                  </div>
                  <div>
                    <label className="block text-[11px] font-bold text-muted font-mono uppercase">{t.storageMode}</label>
                    <select
                      value={newStorageMode}
                      onChange={(e) => setNewStorageMode(e.target.value as any)}
                      className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 font-mono text-xs text-fg focus:border-accent focus:outline-none"
                    >
                      <option value="secure">{t.storageSecure}</option>
                      <option value="session">{t.storageSession}</option>
                    </select>
                  </div>
                </div>
                <div>
                  <label className="block text-[11px] font-bold text-muted font-mono uppercase">API Token</label>
                  <input
                    type="password"
                    placeholder="Enter API token"
                    value={newToken}
                    onChange={(e) => setNewToken(e.target.value)}
                    className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 font-mono text-xs text-fg focus:border-accent focus:outline-none"
                  />
                </div>
                <div className="flex justify-end gap-2 pt-2">
                  <button
                    type="button"
                    onClick={() => setShowAddConn(false)}
                    className="rounded-lg border border-line px-3 py-1.5 font-mono text-xs text-muted hover:text-fg"
                  >
                    {t.cancel}
                  </button>
                  <button
                    type="button"
                    onClick={handleConnectProvider}
                    disabled={connActionLoading}
                    className="rounded-lg bg-accent px-4 py-1.5 font-mono text-xs font-bold text-white hover:bg-accent-strong disabled:opacity-50"
                  >
                    {connActionLoading ? "Connecting…" : "Store & Connect"}
                  </button>
                </div>
              </div>
            )}

            {/* List Connections */}
            {connectionsLoading ? (
              <div className="py-8 text-center font-mono text-xs text-muted">Loading connections…</div>
            ) : connections.length === 0 ? (
              <div className="rounded-xl border border-line bg-surface/30 p-8 text-center">
                <Shield className="h-8 w-8 text-muted mx-auto mb-2 opacity-50" />
                <p className="font-mono text-xs text-muted">{t.noConnections}</p>
              </div>
            ) : (
              <div className="space-y-3">
                {connections.map((c) => {
                  const affected = projects.filter(
                    (p) =>
                      p.config?.publishing.connectionID === c.connectionID ||
                      p.config?.frontend?.connectionID === c.connectionID
                  );
                  return (
                    <div
                      key={c.connectionID}
                      className="flex items-center justify-between rounded-xl border border-line bg-surface/60 p-4"
                    >
                      <div className="space-y-1">
                        <div className="flex items-center gap-2">
                          <span className="font-bold text-xs text-fg uppercase font-mono">{c.provider}</span>
                          <span className="rounded border border-accent/20 bg-accent/10 px-2 py-0.5 font-mono text-[10px] text-accent">
                            {c.storageMode === "secure" ? t.storageSecure : t.storageSession}
                          </span>
                        </div>
                        <div className="flex items-center gap-3 font-mono text-[11px] text-faint">
                          <span>ID: {c.connectionID}</span>
                          <span>·</span>
                          <span>
                            {t.affectedProjects}: {affected.length}
                          </span>
                          {affected.length > 0 && (
                            <span className="text-muted">
                              ({affected.map((p) => p.name).join(", ")})
                            </span>
                          )}
                        </div>
                      </div>
                      <button
                        onClick={() => handleDisconnectProvider(c.connectionID)}
                        disabled={connActionLoading}
                        className="flex items-center gap-1 rounded-lg border border-bad/30 bg-bad/10 px-3 py-1.5 font-mono text-xs text-bad-fg hover:bg-bad/20 disabled:opacity-50"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                        {t.disconnectProvider}
                      </button>
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        )}

        {/* TAB 4: DIAGNOSTICS */}
        {activeTab === "diagnostics" && (
          <div className="space-y-6">
            <div>
              <h2 className="text-sm font-bold text-fg">{t.settingsDiagnostics}</h2>
              <p className="text-xs text-muted mt-0.5">{t.diagnosticsSectionDesc}</p>
            </div>

            {toolMsg && (
              <div
                className={`rounded-lg border p-3 text-xs font-mono ${
                  toolMsg.ok
                    ? "border-ok/30 bg-ok/10 text-ok-fg"
                    : "border-bad/30 bg-bad/10 text-bad-fg"
                }`}
              >
                {toolMsg.text}
              </div>
            )}

            {/* System Specs */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-3">
              <label className="block text-xs font-bold font-mono uppercase text-muted">
                System Hardware & Host
              </label>
              <div className="grid grid-cols-2 md:grid-cols-4 gap-4 font-mono text-xs">
                <div className="bg-bg p-3 rounded-lg border border-line">
                  <span className="text-[10px] text-faint uppercase block">OS / Kernel</span>
                  <span className="font-semibold text-fg">{sysInfo?.os || "Linux"}</span>
                </div>
                <div className="bg-bg p-3 rounded-lg border border-line">
                  <span className="text-[10px] text-faint uppercase block">Architecture</span>
                  <span className="font-semibold text-fg">{sysInfo?.arch || "amd64"}</span>
                </div>
                <div className="bg-bg p-3 rounded-lg border border-line">
                  <span className="text-[10px] text-faint uppercase block">Total RAM</span>
                  <span className="font-semibold text-fg">{systemRAM} MB</span>
                </div>
                <div className="bg-bg p-3 rounded-lg border border-line">
                  <span className="text-[10px] text-faint uppercase block">CPU Cores</span>
                  <span className="font-semibold text-fg">{cpuMax} Cores</span>
                </div>
              </div>
            </div>

            {/* Cloudflare Tool */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-3 font-mono text-xs">
              <div className="flex items-center justify-between">
                <div>
                  <span className="font-bold text-fg">Cloudflared Binary</span>
                  <p className="text-[11px] text-muted">Used for zero-config HTTP reverse tunneling</p>
                </div>
                <button
                  type="button"
                  onClick={handleInstallCloudflared}
                  disabled={installingCf || !!connectorOperation}
                  className="flex items-center gap-1.5 rounded-lg border border-accent/30 bg-accent/10 px-3 py-1.5 text-accent hover:bg-accent/20 font-bold"
                >
                  <Download className="h-3.5 w-3.5" />
                  {installingCf || connectorOperation ? "Installing…" : "Install / Update cloudflared"}
                </button>
              </div>
              {connectorOperation && <button type="button" className="rounded-lg border border-line px-3 py-1.5" onClick={() => { void CancelOperation(connectorOperation).catch(err => setToolMsg({ text: String(err), ok: false })); }}>Cancel installation</button>}
              <div className="pt-2">
                <label className="block text-[10px] font-bold text-faint uppercase">
                  {t.cloudflaredPathLabel}
                </label>
                <div className="flex gap-2 mt-1">
                  <input
                    type="text"
                    placeholder="/usr/local/bin/cloudflared (optional override)"
                    value={cloudflaredDraftPath}
                    onChange={(e) => setCloudflaredDraftPath(e.target.value)}
                    className="flex-1 rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none text-xs"
                  />
                  <button
                    type="button"
                    onClick={handleSaveCloudflaredOverride}
                    className="rounded-lg border border-line bg-surface px-4 py-2 hover:border-line-strong"
                  >
                    Save Override
                  </button>
                </div>
              </div>
            </div>

            {/* Bun Portable Tool */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-3 font-mono text-xs">
              <div className="flex items-center justify-between">
                <div>
                  <span className="font-bold text-fg">Bun Portable Runtime</span>
                  <p className="text-[11px] text-muted">Fast JavaScript runtime fallback for systems without Node</p>
                </div>
                <button
                  type="button"
                  onClick={handleInstallBun}
                  disabled={installingBun}
                  className="flex items-center gap-1.5 rounded-lg border border-accent/30 bg-accent/10 px-3 py-1.5 text-accent hover:bg-accent/20 font-bold"
                >
                  <Download className="h-3.5 w-3.5" />
                  {installingBun ? "Downloading…" : "Download Bun Portable"}
                </button>
              </div>
            </div>

            {/* About & Version */}
            <div className="rounded-xl border border-line bg-surface/50 p-5 space-y-2 font-mono text-xs">
              <div className="flex justify-between items-center">
                <span className="text-muted">{t.appVersionLabel}:</span>
                <span className="font-bold text-fg">{APP_VERSION}</span>
              </div>
              <div className="flex justify-between items-center">
                <span className="text-muted">{t.repoLabel}:</span>
                <a
                  href={REPO_URL}
                  onClick={(e) => {
                    e.preventDefault();
                    BrowserOpenURL(REPO_URL);
                  }}
                  className="flex items-center gap-1 text-accent hover:underline cursor-pointer"
                >
                  MawanRequiem/PoorCloud <ExternalLink className="h-3 w-3" />
                </a>
              </div>
              <div className="pt-2 text-[11px] text-faint text-center border-t border-line mt-2">
                {t.madeWith}
              </div>
            </div>
          </div>
        )}
      </div>
    </div>
  );
};

export default Settings;
