import { useUnsavedNavigation } from "../lib/useUnsavedNavigation";
import {formatEnvironment, parseEnvironment} from "../lib/environment";
import React, { useState, useEffect } from "react";
import {
  ArrowLeft,
  Sun,
  Moon,
  Monitor,
  HardDrive,
  Cpu,
  Key,
  Terminal,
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
  CheckUpdates,
  DownloadUpdate,
  InstallDownloadedUpdate,
} from "../../wailsjs/go/main/App";
import { BrowserOpenURL } from "../../wailsjs/runtime/runtime";
import { useLang } from "../i18n";
import { useTheme, type Theme } from "../theme";
import type { core } from "../../wailsjs/go/models";
import type { ProjectState } from "../types";
import { RuntimeInventory } from "../components/RuntimeInventory";

interface SettingsProps {
  sidebarOpen: boolean;
  onBack: () => void;
  projects?: ProjectState[];
  discoveredUpdate?: core.UpdateState;
}

type TabKey = "general" | "defaults" | "connections" | "runtimes" | "diagnostics";

const defaultHostProtection: core.HostProtection = {
  mode: "warn", cpuHeadroom: 0, memoryHeadroomMB: 0, cpuWarningPercent: 0, memoryWarningPercent: 0,
};

export const autoUpdateCheckKey = "lc-auto-update-check";
const REPO_URL = "https://github.com/MawanRequiem/PoorCloud";
const canInstallDownloadedUpdate = (
  updateState: core.UpdateState | null | undefined,
  downloadedVersion?: string,
  downloadedName?: string,
): boolean => !updateState?.packageManaged
  && !!updateState?.manifest
  && downloadedVersion === updateState.manifest.version
  && !!downloadedName
  && (downloadedName.endsWith("-installer.exe") || downloadedName.endsWith(".AppImage"));
export const Settings: React.FC<SettingsProps> = ({
  sidebarOpen,
  onBack,
  projects = [],
  discoveredUpdate,
}) => {
  const { lang, setLang, t } = useLang();
  const text = (en: string, id: string) => lang === "id" ? id : en;
  const { setTheme, previewTheme } = useTheme();

  const [activeTab, setActiveTab] = useState<TabKey>("general");
  const [configReadError, setConfigReadError] = useState<string | null>(null);
  const [globalEnvironment, setGlobalEnvironment] = useState("");
  const [savedEnvironment, setSavedEnvironment] = useState("");
  const [environmentStatus, setEnvironmentStatus] = useState("");
  const [environmentSaving, setEnvironmentSaving] = useState(false);
  const saveEnvironment = async () => {
    setEnvironmentSaving(true);
    try {
      const values = parseEnvironment(globalEnvironment);
      const config = await LoadConfig();
      config.environment = values;
      await SaveConfig(config);
      const saved = formatEnvironment(values);
      setGlobalEnvironment(saved);
      setSavedEnvironment(saved);
      setEnvironmentStatus(text("Saved. Restart or rebuild opted-in services to use the changes.", "Tersimpan. Mulai ulang atau bangun ulang layanan yang memilih untuk menggunakan perubahan ini."));
    } catch (err) { setEnvironmentStatus(String(err)); }
    finally { setEnvironmentSaving(false); }
  };
  const [retention,setRetention] = useState<core.LogRetention>({days:7,projectMB:100,totalMB:500});
  const [retentionStatus,setRetentionStatus] = useState("");
  const [retentionSaving,setRetentionSaving] = useState(false);
  const saveRetention = async () => {
    setRetentionSaving(true);
    try {
      const cfg = await LoadConfig();
      cfg.logRetention = retention;
      await SaveConfig(cfg);
      setRetentionStatus(text("Log retention saved.", "Retensi log tersimpan."));
    } catch (error) { setRetentionStatus(String(error)); }
    finally { setRetentionSaving(false); }
  };
  const [autoUpdateCheck, setAutoUpdateCheck] = useState(() => localStorage.getItem(autoUpdateCheckKey) !== "false");
  const [manualUpdate,setManualUpdate] = useState<core.UpdateState | null>();
  const updateState = manualUpdate === undefined ? discoveredUpdate : manualUpdate;
  const releaseNotesURL = updateState?.manifest ? `${REPO_URL}/releases/tag/${encodeURIComponent(updateState.manifest.version)}` : undefined;
  const [updateBusy,setUpdateBusy] = useState(false);
  const [updateMessage,setUpdateMessage] = useState("");
  const [downloadedUpdate,setDownloadedUpdate] = useState<{version:string;name:string}>();
  const installUpdate = async () => {
    if (!downloadedUpdate) return;
    setUpdateBusy(true);
    try { await InstallDownloadedUpdate(downloadedUpdate.version,downloadedUpdate.name); }
    catch(err) { setUpdateMessage(String(err)); }
    finally { setUpdateBusy(false); }
  };
  const checkUpdates = async () => {
    setUpdateBusy(true);setUpdateMessage("");
    try{setManualUpdate(await CheckUpdates());}catch(err){setManualUpdate(null);setUpdateMessage(String(err));}finally{setUpdateBusy(false);}
  };
  const downloadUpdate = async (name:string) => {
    if(!updateState?.manifest)return;
    setUpdateBusy(true);setUpdateMessage("");
    const version=updateState.manifest.version;
    setDownloadedUpdate(undefined);
    try{const path=await DownloadUpdate(version,name);setDownloadedUpdate({version,name});setUpdateMessage(text(`Verified download: ${path}. Installation requires confirmation. Portable archives must be extracted manually.`, `Unduhan terverifikasi: ${path}. Instalasi memerlukan konfirmasi. Arsip portabel harus diekstrak secara manual.`));}catch(err){setUpdateMessage(String(err));}finally{setUpdateBusy(false);}
  };
  const [savedProtection, setSavedProtection] = useState<core.HostProtection>();
  const [protection, setProtection] = useState(defaultHostProtection);
  const [protectionSaving, setProtectionSaving] = useState(false);
  const [protectionError, setProtectionError] = useState("");
  const protectionDirty = !!savedProtection && JSON.stringify(protection) !== JSON.stringify(savedProtection);

  const saveProtection = async () => {
    setProtectionSaving(true);
    setProtectionError("");
    try {
      const current = await LoadConfig();
      current.hostProtection = protection;
      await SaveConfig(current);
      setSavedProtection(protection);
    } catch (err) {
      setProtectionError(String(err));
    } finally {
      setProtectionSaving(false);
    }
  };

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
      setDefaultsError(text(`Memory limit must be between 256 MB and ${systemRAM} MB.`, `Batas memori harus antara 256 MB dan ${systemRAM} MB.`));
      return;
    }
    if (draftDefaultCPU < 0.25 || draftDefaultCPU > cpuMax) {
      setDefaultsError(text(`CPU limit must be between 0.25 and ${cpuMax} cores.`, `Batas CPU harus antara 0,25 dan ${cpuMax} inti.`));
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
      setConnError(null);
    } catch (err) {
      setConnError(String(err));
    } finally {
      setConnectionsLoading(false);
    }
  };

  const handleConnectProvider = async () => {
    setConnError(null);
    if (!newToken.trim()) {
      setConnError(text("Token cannot be empty", "Token tidak boleh kosong"));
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
    if (!confirm(text("Disconnect this provider credential?", "Putuskan kredensial penyedia ini?"))) return;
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
        const environment = formatEnvironment(cfg?.environment);
        setGlobalEnvironment(environment);
        setSavedEnvironment(environment);
        if (cfg?.logRetention) setRetention(cfg.logRetention);
        const policy = { ...defaultHostProtection, ...cfg?.hostProtection, mode: cfg?.hostProtection?.mode || "warn" };
        setSavedProtection(policy);
        setProtection(policy);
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
    } catch (err) {
      setToolMsg({ text: String(err), ok: false });
    }
  };

  useEffect(() => {
    void loadDiagnostics();
    void loadConnections();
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
      setToolMsg({ text: text("Custom cloudflared path saved.", "Jalur cloudflared khusus berhasil disimpan."), ok: true });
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
        setToolMsg({ text: operation.status === "succeeded" ? text("cloudflared successfully installed.", "cloudflared berhasil diinstal.") : operation.message || text("Installation canceled.", "Instalasi dibatalkan."), ok: operation.status === "succeeded" });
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


  const isDirty = isGeneralDirty || isDefaultsDirty || protectionDirty || globalEnvironment !== savedEnvironment;

  useUnsavedNavigation(isDirty);
  const handleBack = () => {
    if (isDirty) {
      if (!confirm(text("You have unsaved changes in Settings. Discard changes and leave?", "Ada perubahan Settings yang belum disimpan. Buang perubahan dan keluar?"))) {
        return;
      }
    }
    previewTheme(null);
    onBack();
  };

  const sections = [
    { key: "general", name: t.settingsGeneral, icon: Monitor, dirty: isGeneralDirty },
    { key: "defaults", name: t.settingsDefaults, icon: Layers, dirty: isDefaultsDirty || protectionDirty },
    { key: "connections", name: t.settingsConnections, icon: Key, dirty: false },
    { key: "runtimes", name: text("Runtimes", "Runtime"), icon: Cpu, dirty: false },
    { key: "diagnostics", name: t.settingsDiagnostics, icon: Terminal, dirty: false },
  ] as const;

  return (
    <div className={`workspace ${sidebarOpen ? "rail-open" : ""}`}>
      <div className="page-frame text-sm text-fg [overflow-wrap:anywhere]">
        <header className="mb-6 flex items-center gap-3">
          <button onClick={handleBack} aria-label={t.back}
            className="grid size-10 shrink-0 cursor-pointer place-items-center rounded-lg border border-line bg-surface text-muted transition-colors hover:border-line-strong hover:text-fg">
            <ArrowLeft size={18} aria-hidden />
          </button>
          <h1 className="text-[28px] font-semibold tracking-tight">{t.settings}</h1>
        </header>
        {configReadError && (
          <div className="mb-6 rounded-xl border border-bad/30 bg-bad/10 p-4 text-[13px] text-bad-fg flex items-start gap-3">
            <AlertTriangle className="w-5 h-5 shrink-0 text-bad" />
            <div>
              <p className="font-semibold">{text("Configuration Read-Only Error", "Kesalahan Konfigurasi Hanya-Baca")}</p>
              <p className="mt-1 opacity-90">{configReadError}</p>
              <p className="mt-1 text-xs opacity-75">{text("Settings changes cannot be saved until configuration issues are resolved to avoid corrupting data.", "Perubahan Settings tidak dapat disimpan sampai masalah konfigurasi diperbaiki, untuk mencegah kerusakan data.")}</p>
            </div>
          </div>
        )}
        <div className="grid items-start gap-5 xl:grid-cols-[220px_minmax(0,1fr)] xl:gap-8">
          <nav aria-label={t.settings} className="grid grid-cols-2 gap-1 rounded-2xl border border-line bg-surface p-1.5 md:flex md:flex-wrap xl:sticky xl:top-6 xl:grid xl:grid-cols-1">
            {sections.map(({ key, name, icon: Icon, dirty }) => (
              <button key={key} onClick={() => setActiveTab(key)} aria-current={activeTab === key ? "page" : undefined}
                className={`flex min-h-10 cursor-pointer items-center gap-2 rounded-lg px-3 py-2 text-left text-[13px] font-medium transition-colors ${activeTab === key ? "bg-accent/10 text-accent" : "text-muted hover:bg-raised hover:text-fg"}`}>
                <Icon size={16} aria-hidden className="shrink-0" />
                {name}
                {dirty && <span className="ml-auto size-1.5 shrink-0 rounded-full bg-warn" aria-hidden />}
              </button>
            ))}
          </nav>
          <div className="min-w-0 space-y-4">
        {activeTab === "runtimes" && <RuntimeInventory projects={projects} />}
        {/* TAB 1: GENERAL */}
        {activeTab === "general" && (
          <div className="space-y-4">
            <div>
              <h2 className="text-lg font-semibold tracking-tight text-fg">{t.settingsGeneral}</h2>
              <p className="text-[13px] text-muted mt-1">{t.generalSectionDesc}</p>
            </div>

            {/* Appearance / Theme */}
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-4">
              <label className="block text-sm font-semibold text-fg">
                {t.theme}
              </label>
              <div className="grid gap-2 sm:grid-cols-3">
                {[
                  { key: "system", label: t.themeSystem, icon: Monitor },
                  { key: "light", label: t.themeLight, icon: Sun },
                  { key: "dark", label: t.themeDark, icon: Moon },
                ].map(({ key, label, icon: Icon }) => (
                  <button
                    key={key}
                    type="button"
                    aria-pressed={draftTheme === key}
                    onClick={() => setDraftTheme(key as Theme)}
                    className={`flex items-center justify-center gap-2 rounded-lg border min-h-10 px-2 py-2 text-[13px] cursor-pointer transition-colors ${
                      draftTheme === key
                        ? "border-accent bg-accent/10 text-accent font-semibold"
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
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-4">
              <label className="block text-sm font-semibold text-fg">
                Language / Bahasa
              </label>
              <div className="grid gap-2 sm:grid-cols-2">
                {[
                  { key: "en", label: "English" },
                  { key: "id", label: "Bahasa Indonesia" },
                ].map(({ key, label }) => (
                  <button
                    key={key}
                    type="button"
                    aria-pressed={draftLang === key}
                    onClick={() => setDraftLang(key as "en" | "id")}
                    className={`flex items-center justify-center gap-2 rounded-lg border min-h-10 px-2 py-2 text-[13px] cursor-pointer transition-colors ${
                      draftLang === key
                        ? "border-accent bg-accent/10 text-accent font-semibold"
                        : "border-line bg-bg text-muted hover:border-line-strong hover:text-fg"
                    }`}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>

            {/* Notifications */}
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-3">
              <div>
                <label className="block text-sm font-semibold text-fg">
                  {t.notifications}
                </label>
                <p className="text-xs text-muted mt-1">{t.toastNotice}</p>
              </div>
              <div className="divide-y divide-line">
                <label className="flex items-center gap-3 min-h-10 text-sm text-fg cursor-pointer">
                  <input
                    type="checkbox"
                    checked={draftNotifyTunnel}
                    onChange={(e) => setDraftNotifyTunnel(e.target.checked)}
                    className="size-4 shrink-0 cursor-pointer rounded accent-accent"
                  />
                  {t.notifyTunnel}
                </label>
                <label className="flex items-center gap-3 min-h-10 text-sm text-fg cursor-pointer">
                  <input
                    type="checkbox"
                    checked={draftNotifyCrash}
                    onChange={(e) => setDraftNotifyCrash(e.target.checked)}
                    className="size-4 shrink-0 cursor-pointer rounded accent-accent"
                  />
                  {t.notifyCrash}
                </label>
              </div>
            </div>

            {/* General Actions */}
            <div className="flex flex-wrap items-center justify-between gap-3 pt-2">
              <div role="status" className="flex items-center gap-2 text-[13px]">
                {generalSuccess && (
                  <span className="flex items-center gap-1 text-ok-fg">
                    <Check className="h-3.5 w-3.5" /> {t.saved}
                  </span>
                )}
              </div>
              <div className="flex flex-wrap gap-2">
                <button
                  type="button"
                  onClick={handleDiscardGeneral}
                  disabled={!isGeneralDirty || generalSaving}
                  className="rounded-lg border border-line px-4 py-2 text-[13px] text-muted hover:border-line-strong hover:text-fg disabled:opacity-40"
                >
                  {t.discardChanges}
                </button>
                <button
                  type="button"
                  onClick={handleSaveGeneral}
                  disabled={!isGeneralDirty || generalSaving}
                  className="rounded-lg bg-accent px-4 h-10 text-[13px] font-semibold text-on-accent hover:bg-accent-strong disabled:opacity-40"
                >
                  {generalSaving ? t.saving : t.saveChanges}
                </button>
              </div>
            </div>
          </div>
        )}

        {/* TAB 2: DEFAULTS */}
        {activeTab === "defaults" && (
          <div className="space-y-4">
            <div>
              <h2 className="text-lg font-semibold tracking-tight text-fg">{t.settingsDefaults}</h2>
              <p className="text-[13px] text-muted mt-1">{t.defaultsSectionDesc}</p>
              <p className="mt-2 text-[13px] text-muted bg-raised border border-line rounded-lg p-3">
                {t.defaultsNote}
              </p>
            </div>

            {defaultsError && (
              <div className="rounded-lg border border-bad/30 bg-bad/10 p-3 text-xs text-bad-fg">
                {defaultsError}
              </div>
            )}

            <form className="space-y-3 rounded-xl border border-line bg-surface p-5" onSubmit={e => { e.preventDefault(); void saveProtection(); }}>
              <h3 className="font-semibold">{text("Resource limits", "Batas sumber daya")}</h3>
              <p className="text-muted">{text("Subtract these amounts from the CPU and RAM available to projects. This does not reserve resources. Set a warning to 0 to turn it off.", "Nilai ini mengurangi jatah CPU dan RAM untuk proyek, bukan mencadangkannya. Isi 0 untuk mematikan peringatan.")}</p>
              <fieldset disabled={!savedProtection || !!configReadError || protectionSaving} className="grid gap-3 sm:grid-cols-2">
                <label className="grid gap-1 sm:col-span-2">
                  {text("If projects exceed available CPU or RAM", "Jika proyek melebihi CPU atau RAM yang tersedia")}
                  <select className="panel-input" value={protection.mode} onChange={e => setProtection({ ...protection, mode: e.target.value })}>
                    <option value="warn">{text("Warn me", "Beri peringatan")}</option>
                    <option value="strict">{text("Block the change", "Blokir perubahan")}</option>
                    <option value="unrestricted">{text("Allow without warning", "Izinkan tanpa peringatan")}</option>
                  </select>
                </label>
                {([
                  ["cpuHeadroom", text("CPU excluded from project limits (cores)", "CPU di luar batas proyek (inti)"), "any", undefined],
                  ["memoryHeadroomMB", text("RAM excluded from project limits (MB)", "RAM di luar batas proyek (MB)"), 1, undefined],
                  ["cpuWarningPercent", text("CPU warning (%)", "Peringatan CPU (%)"), 1, 100],
                  ["memoryWarningPercent", text("RAM warning (%)", "Peringatan RAM (%)"), 1, 100],
                ] as const).map(([key, label, step, max]) => <label key={key} className="grid gap-1">
                  {label}
                  <input className="panel-input" type="number" min={0} max={max} step={step} value={protection[key]} onChange={e => setProtection({ ...protection, [key]: Number(e.target.value) })} />
                </label>)}
              </fieldset>
              {protectionError && <p role="alert" className="text-bad-fg">{protectionError}</p>}
              <div className="flex flex-wrap gap-2">
                <button type="button" className="panel-button" disabled={!protectionDirty || protectionSaving} onClick={() => { if (savedProtection) setProtection(savedProtection); setProtectionError(""); }}>{t.discardChanges}</button>
                <button type="submit" className="panel-button panel-primary" disabled={!protectionDirty || protectionSaving || !!configReadError}>{protectionSaving ? t.saving : text("Save resource limits", "Simpan batas sumber daya")}</button>
              </div>
            </form>

            {/* Runtime preference */}
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-4">
              <label className="block text-sm font-semibold text-fg">
                {t.defaultRuntime}
              </label>
              <div className="grid gap-2 sm:grid-cols-3">
                {[
                  { key: "auto", label: t.runtimeAuto },
                  { key: "node", label: "Node.js" },
                  { key: "bun", label: "Bun" },
                ].map(({ key, label }) => (
                  <button
                    key={key}
                    type="button"
                    aria-pressed={draftDefaultRuntime === key}
                    onClick={() => setDraftDefaultRuntime(key)}
                    className={`flex items-center justify-center gap-2 rounded-lg border min-h-10 px-2 py-2 text-[13px] cursor-pointer transition-colors ${
                      draftDefaultRuntime === key
                        ? "border-accent bg-accent/10 text-accent font-semibold"
                        : "border-line bg-bg text-muted hover:border-line-strong hover:text-fg"
                    }`}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>

            {/* Memory Limit */}
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-3">
              <div className="flex flex-wrap justify-between items-center gap-2">
                <label className="text-sm font-semibold text-fg flex items-center gap-2">
                  <HardDrive className="h-4 w-4" /> {t.memoryLimit}
                </label>
                <div className="flex items-center gap-1 font-mono text-xs">
                  <input
                    type="number"
                    aria-label={t.memoryLimit} value={draftDefaultMem}
                    min={256}
                    max={systemRAM}
                    step={128}
                    onChange={(e) => setDraftDefaultMem(Number(e.target.value))}
                    className="w-24 h-10 rounded-lg border border-line bg-bg px-2 py-1 text-right text-fg focus:border-accent focus:outline-none"
                  />
                  <span className="text-muted">MB</span>
                </div>
              </div>
              <input
                type="range"
                min={256}
                max={systemRAM}
                step={128}
                aria-label={t.memoryLimit} value={draftDefaultMem}
                onChange={(e) => setDraftDefaultMem(Number(e.target.value))}
                className="w-full h-5 cursor-pointer accent-accent"
              />
              <div className="flex justify-between text-xs font-mono text-muted">
                <span>256 MB</span>
                <span>Max: {systemRAM} MB</span>
              </div>
            </div>

            {/* CPU Cores */}
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-3">
              <div className="flex flex-wrap justify-between items-center gap-2">
                <label className="text-sm font-semibold text-fg flex items-center gap-2">
                  <Cpu className="h-4 w-4" /> {t.cpuCores}
                </label>
                <div className="flex items-center gap-1 font-mono text-xs">
                  <input
                    type="number"
                    aria-label={t.cpuCores} value={draftDefaultCPU}
                    min={0.25}
                    max={cpuMax}
                    step={0.25}
                    onChange={(e) => setDraftDefaultCPU(Number(e.target.value))}
                    className="w-24 h-10 rounded-lg border border-line bg-bg px-2 py-1 text-right text-fg focus:border-accent focus:outline-none"
                  />
                  <span className="text-muted">{text("Cores", "Inti")}</span>
                </div>
              </div>
              <input
                type="range"
                min={0.25}
                max={cpuMax}
                step={0.25}
                aria-label={t.cpuCores} value={draftDefaultCPU}
                onChange={(e) => setDraftDefaultCPU(Number(e.target.value))}
                className="w-full h-5 cursor-pointer accent-accent"
              />
              <div className="flex justify-between text-xs font-mono text-muted">
                <span>0.25</span>
                <span>Max: {cpuMax} Cores</span>
              </div>
            </div>

            {/* Defaults Actions */}
            <div className="flex flex-wrap items-center justify-between gap-3 pt-2">
              <div role="status" className="flex items-center gap-2 text-[13px]">
                {defaultsSuccess && (
                  <span className="flex items-center gap-1 text-ok-fg">
                    <Check className="h-3.5 w-3.5" /> {t.saved}
                  </span>
                )}
              </div>
              <div className="flex flex-wrap gap-2">
                <button
                  type="button"
                  onClick={handleDiscardDefaults}
                  disabled={!isDefaultsDirty || defaultsSaving}
                  className="rounded-lg border border-line px-4 py-2 text-[13px] text-muted hover:border-line-strong hover:text-fg disabled:opacity-40"
                >
                  {t.discardChanges}
                </button>
                <button
                  type="button"
                  onClick={handleSaveDefaults}
                  disabled={!isDefaultsDirty || defaultsSaving}
                  className="rounded-lg bg-accent px-4 h-10 text-[13px] font-semibold text-on-accent hover:bg-accent-strong disabled:opacity-40"
                >
                  {defaultsSaving ? t.saving : t.saveChanges}
                </button>
              </div>
            </div>
          </div>
        )}

        {/* TAB 3: CONNECTIONS */}
        {activeTab === "connections" && (
          <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div>
                <h2 className="text-lg font-semibold tracking-tight text-fg">{t.settingsConnections}</h2>
                <p className="text-[13px] text-muted mt-1">{t.connectionsSectionDesc}</p>
              </div>
              <button
                type="button"
                onClick={() => setShowAddConn(!showAddConn)}
                className="flex items-center gap-1.5 rounded-lg bg-accent px-3 h-10 text-[13px] font-semibold text-on-accent hover:bg-accent-strong"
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
              <div className="rounded-2xl border border-line bg-surface p-5 space-y-4">
                <h3 className="text-sm font-semibold text-fg">{text("New Provider Connection", "Koneksi penyedia baru")}</h3>
                <div className="grid gap-2 sm:grid-cols-2">
                  <div>
                    <label htmlFor="settings-provider" className="block text-xs font-medium text-muted">{text("Provider", "Penyedia")}</label>
                    <select
                      id="settings-provider" value={newProvider}
                      onChange={(e) => setNewProvider(e.target.value as any)}
                      className="mt-1 min-w-0 w-full rounded-lg border border-line bg-bg px-3 h-10 text-[13px] text-fg focus:border-accent focus:outline-none"
                    >
                      <option value="vercel">Vercel</option>
                      <option value="cloudflare">Cloudflare</option>
                    </select>
                  </div>
                  <div>
                    <label htmlFor="settings-storage" className="block text-xs font-medium text-muted">{t.storageMode}</label>
                    <select
                      id="settings-storage" value={newStorageMode}
                      onChange={(e) => setNewStorageMode(e.target.value as any)}
                      className="mt-1 min-w-0 w-full rounded-lg border border-line bg-bg px-3 h-10 text-[13px] text-fg focus:border-accent focus:outline-none"
                    >
                      <option value="secure">{t.storageSecure}</option>
                      <option value="session">{t.storageSession}</option>
                    </select>
                  </div>
                </div>
                <div>
                  <label htmlFor="settings-token" className="block text-xs font-medium text-muted">{text("API Token", "Token API")}</label>
                  <input
                    type="password"
                    placeholder={text("Enter API token", "Masukkan token API")}
                    id="settings-token" value={newToken}
                    onChange={(e) => setNewToken(e.target.value)}
                    className="mt-1 min-w-0 w-full rounded-lg border border-line bg-bg px-3 h-10 text-[13px] text-fg focus:border-accent focus:outline-none"
                  />
                </div>
                <div className="flex flex-wrap justify-end gap-2 pt-2">
                  <button
                    type="button"
                    onClick={() => setShowAddConn(false)}
                    className="rounded-lg border border-line px-3 h-10 text-[13px] text-[13px] text-muted hover:text-fg"
                  >
                    {t.cancel}
                  </button>
                  <button
                    type="button"
                    onClick={handleConnectProvider}
                    disabled={connActionLoading}
                    className="rounded-lg bg-accent px-4 h-10 text-[13px] font-semibold text-on-accent hover:bg-accent-strong disabled:opacity-50"
                  >
                    {connActionLoading ? text("Connecting…", "Menghubungkan…") : text("Store & Connect", "Simpan & Hubungkan")}
                  </button>
                </div>
              </div>
            )}

            {/* List Connections */}
            {connectionsLoading ? (
              <div className="py-8 text-center text-[13px] text-muted">{text("Loading connections…", "Memuat koneksi…")}</div>
            ) : connections.length === 0 ? (
              <div className="rounded-2xl border border-line bg-surface p-8 text-center">
                <Shield className="h-8 w-8 text-muted mx-auto mb-2 opacity-50" />
                <p className="text-[13px] text-muted">{t.noConnections}</p>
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
                      className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-line bg-surface p-4"
                    >
                      <div className="space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="text-sm font-semibold text-fg capitalize">{c.provider}</span>
                          <span className="rounded border border-accent/20 bg-accent/10 px-2 py-0.5 text-xs text-accent">
                            {c.storageMode === "secure" ? t.storageSecure : t.storageSession}
                          </span>
                        </div>
                        <div className="flex flex-wrap items-center gap-2 text-[13px] text-muted">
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
                    type="button"
                    onClick={() => handleDisconnectProvider(c.connectionID)}
                        disabled={connActionLoading}
                        className="flex items-center gap-1 rounded-lg border border-bad/30 bg-bad/10 px-3 h-10 text-[13px] text-[13px] text-bad-fg hover:bg-bad/20 disabled:opacity-50"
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
          <div className="space-y-4">
            <div>
              <h2 className="text-lg font-semibold tracking-tight text-fg">{t.settingsDiagnostics}</h2>
              <p className="text-[13px] text-muted mt-1">{t.diagnosticsSectionDesc}</p>
            </div>

            {toolMsg && (
              <div
                className={`rounded-lg border p-3 text-[13px] ${
                  toolMsg.ok
                    ? "border-ok/30 bg-ok/10 text-ok-fg"
                    : "border-bad/30 bg-bad/10 text-bad-fg"
                }`}
              >
                {toolMsg.text}
              </div>
            )}

            {/* System Specs */}
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-3">
              <label className="block text-sm font-semibold text-fg">
                {text("System Hardware & Host", "Perangkat Keras & Host Sistem")}
              </label>
              <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
                <div className="rounded-lg bg-bg p-3">
                  <span className="mb-1 block text-xs text-muted">OS / Kernel</span>
                  <span className="font-semibold text-fg">{sysInfo?.os || "—"}</span>
                </div>
                <div className="rounded-lg bg-bg p-3">
                  <span className="mb-1 block text-xs text-muted">{text("Architecture", "Arsitektur")}</span>
                  <span className="font-semibold text-fg">{sysInfo?.arch || "—"}</span>
                </div>
                <div className="rounded-lg bg-bg p-3">
                  <span className="mb-1 block text-xs text-muted">{"Total RAM"}</span>
                  <span className="font-semibold text-fg">{systemRAM} MB</span>
                </div>
                <div className="rounded-lg bg-bg p-3">
                  <span className="mb-1 block text-xs text-muted">{text("CPU Cores", "Inti CPU")}</span>
                  <span className="font-semibold text-fg">{cpuMax} {text("Cores", "Inti")}</span>
                </div>
              </div>
            </div>

            {/* Cloudflare Tool */}
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-3 text-sm">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                  <span className="font-semibold text-fg">Cloudflared Binary</span>
                  <p className="text-xs text-muted">Used for zero-config HTTP reverse tunneling</p>
                </div>
                <button
                  type="button"
                  onClick={handleInstallCloudflared}
                  disabled={installingCf || !!connectorOperation}
                  className="flex items-center gap-1.5 rounded-lg border border-accent/30 bg-accent/10 px-3 h-10 text-[13px] text-accent hover:bg-accent/20 font-semibold"
                >
                  <Download className="h-3.5 w-3.5" />
                  {installingCf || connectorOperation ? text("Installing…", "Menginstal…") : "Install / Update cloudflared"}
                </button>
              </div>
              {connectorOperation && <button type="button" className="rounded-lg border border-line px-3 h-10 text-[13px]" onClick={() => { void CancelOperation(connectorOperation).catch(err => setToolMsg({ text: String(err), ok: false })); }}>Cancel installation</button>}
              <div className="pt-2">
                <label htmlFor="settings-path" className="block text-xs font-medium text-muted">
                  {t.cloudflaredPathLabel}
                </label>
                <div className="flex flex-wrap gap-2 mt-1">
                  <input
                    type="text"
                    placeholder="/usr/local/bin/cloudflared (optional override)"
                    id="settings-path" value={cloudflaredDraftPath}
                    onChange={(e) => setCloudflaredDraftPath(e.target.value)}
                    className="h-10 min-w-0 flex-1 basis-48 rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none text-xs"
                  />
                  <button
                    type="button"
                    onClick={handleSaveCloudflaredOverride}
                    className="rounded-lg border border-line bg-surface px-4 h-10 text-[13px] hover:border-line-strong"
                  >
                    {text("Save Override", "Simpan Override")}
                  </button>
                </div>
              </div>
            </div>

            <button type="button" className="panel-button" onClick={() => setActiveTab("runtimes")}>{text("Manage runtime versions", "Kelola versi runtime")}</button>

            <section className="rounded-xl border border-line bg-surface p-5 space-y-3">
              <h3 className="font-semibold">{text("Signed updates", "Pembaruan bertanda tangan")}</h3>
              <label className="flex items-center gap-2"><input type="checkbox" checked={autoUpdateCheck} onChange={e => {
                localStorage.setItem(autoUpdateCheckKey, String(e.target.checked));
                setAutoUpdateCheck(e.target.checked);
              }}/>{text("Check for signed updates at startup", "Periksa pembaruan bertanda tangan saat mulai")}</label>
              <button type="button" className="panel-button" disabled={updateBusy} onClick={()=>void checkUpdates()}>{updateBusy?text('Checking…','Memeriksa…'):text('Check for updates','Periksa pembaruan')}</button>
              {updateState&&<div className="space-y-2"><p>{text("Installed", "Terpasang")}: {updateState.installed}</p>{updateState.manifest?<p>{text("Verified release", "Rilis terverifikasi")}: {updateState.manifest.version}</p>:<p>{text("No newer signed release available.", "Tidak ada rilis bertanda tangan yang lebih baru.")}</p>}{updateState.packageManaged?<p className="text-muted">{text("Install updates through your Linux package manager.", "Instal pembaruan melalui pengelola paket Linux.")}</p>:updateState.manifest?.assets.filter(asset=>sysInfo?.os==='windows'?asset.name.endsWith('.exe')||asset.name.endsWith('.zip'):asset.name.endsWith('.AppImage')).map(asset=><button type="button" key={asset.name} className="panel-button mr-2" disabled={updateBusy} onClick={()=>void downloadUpdate(asset.name)}>{text("Download", "Unduh")} {asset.name}</button>)}</div>}
              {canInstallDownloadedUpdate(updateState, downloadedUpdate?.version, downloadedUpdate?.name) && <button type="button" className="panel-button" disabled={updateBusy} onClick={()=>void installUpdate()}>{text("Install verified update", "Instal pembaruan terverifikasi")}</button>}
              {releaseNotesURL && <a className="text-accent underline" href={releaseNotesURL} onClick={e => { e.preventDefault(); BrowserOpenURL(releaseNotesURL); }}>{text("Read release notes", "Baca catatan rilis")}</a>}
              {updateMessage&&<p className="text-muted break-all" role="status">{updateMessage}</p>}
            </section>
            <form className="rounded-xl border border-line bg-surface p-5 space-y-3" onSubmit={e=>{e.preventDefault();void saveEnvironment();}}>
              <h3 className="font-semibold">{text("Global environment", "Lingkungan global")}</h3>
<p className="text-muted">{text("Non-secret variables only. Services opt in to inheritance. Builds can expose these values in browser output.", "Hanya variabel nonrahasia. Layanan dapat memilih untuk mewarisinya. Build dapat menampilkan nilai ini di keluaran browser.")}</p>
<label className="grid gap-1">{text("Global variables (NAME=value)", "Variabel global (NAME=value)")}<textarea className="panel-input scroll-my-2 font-mono" rows={4} disabled={environmentSaving||!!configReadError} value={globalEnvironment} onFocus={e=>e.currentTarget.scrollIntoView({block:'nearest'})} onChange={e=>{setGlobalEnvironment(e.target.value);setEnvironmentStatus('');}}/></label>
              <button type="submit" className="panel-button" disabled={environmentSaving||!!configReadError||globalEnvironment===savedEnvironment}>{text("Save global variables", "Simpan variabel global")}</button>
              {environmentStatus&&<p role="status">{environmentStatus}</p>}
            </form>
            <form className="rounded-xl border border-line bg-surface p-5 space-y-3" onSubmit={e=>{e.preventDefault();void saveRetention();}}>
              <h3 className="font-semibold">{text("Local log retention", "Retensi log lokal")}</h3>
<p className="text-muted">{text("Oldest segments are removed when the age or storage limit is reached.", "Segmen paling lama akan dihapus saat batas usia atau penyimpanan tercapai.")}</p>
              <fieldset disabled={retentionSaving || !!configReadError} className="grid gap-2 sm:grid-cols-3">
                {([['days',text('Keep days','Simpan selama (hari)'),1,30],['projectMB',text('Per project (MB)','Per proyek (MB)'),4,2048],['totalMB',text('Total (MB)','Total (MB)'),4,2048]] as const).map(([key,label,min,max])=><label className="grid gap-1" key={key}>{label}<input className="panel-input" type="number" required min={min} max={max} value={retention[key] || ''} onChange={e=>{setRetentionStatus('');setRetention({...retention,[key]:e.target.valueAsNumber});}}/></label>)}
              </fieldset>
              <button type="submit" className="panel-button" disabled={retentionSaving || !!configReadError}>{text("Save log retention", "Simpan retensi log")}</button>
              {retentionStatus && <p role="status">{retentionStatus}</p>}
            </form>
            {/* About & Version */}
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-2 text-sm">
              <div className="flex flex-wrap justify-between items-center gap-2">
                <span className="text-muted">{t.appVersionLabel}:</span>
                <span className="font-semibold text-fg">{sysInfo?.appVersion ?? updateState?.installed ?? 'Unavailable'}</span>
              </div>
              <div className="flex flex-wrap justify-between items-center gap-2">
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
              <div className="pt-2 text-xs text-muted text-center border-t border-line mt-2">
                {t.madeWith}
              </div>
            </div>
          </div>
        )}
          </div>
        </div>
      </div>
    </div>
  );
};

export default Settings;
