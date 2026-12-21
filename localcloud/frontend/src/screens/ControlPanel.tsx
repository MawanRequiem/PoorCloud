import { useState, useEffect } from "react";
import { motion, AnimatePresence } from "framer-motion";
import {
  AlertTriangle,
  Play,
  Database,
  Globe,
  Terminal,
  Cpu,
  HardDrive,
} from "lucide-react";
import { GetSystemInfo, LoadConfig, ConnectProvider, IsPortBusy, ListProjects, ListConnections } from "../../wailsjs/go/main/App";
import type { core } from "../../wailsjs/go/models";
import { useLang, useT } from "../i18n";

interface ScanResult {
  name: string;
  version: string;
  scripts: Record<string, string>;
  devCommand: string;
  defaultPort: number;
  framework: string;
  hasNode: boolean;
  hasBun: boolean;
  projectPath: string;
}

export interface RunConfig {
  projectPath: string;
  runtime: string;
  scriptName: string;
  port: number;
  memoryMB: number;
  cpuCores: number;
  vercelSync: boolean;
  vercelToken: string;
  vercelProject: string;
  vercelTeam: string;
  vercelEnvKey: string;
  tunnelMode: "ephemeral" | "permanent";
  cfToken: string;
  cfAccount: string;
  cfDomain: string;
  cfTunnelName: string;
  cfConnectionID?: string;
  vercelConnectionID?: string;
}

interface ControlPanelProps {
  scan: ScanResult;
  onGoLive: (config: RunConfig) => void;
  initialConfig?: Partial<RunConfig>;
}

export function ControlPanel({ scan, onGoLive, initialConfig }: ControlPanelProps) {
  const t = useT();
  const { lang } = useLang();
  const [systemRAM, setSystemRAM] = useState(4096);
  const [cpuMax, setCpuMax] = useState(4);
  const [portInvalid, setPortInvalid] = useState(false);
  const [portConflict, setPortConflict] = useState<number | null>(null);

  const [cfConnections, setCfConnections] = useState<core.ProviderConnection[]>([]);
  const [selectedCfConnID, setSelectedCfConnID] = useState<string>(initialConfig?.cfConnectionID || "__new__");
  const [vercelConnections, setVercelConnections] = useState<core.ProviderConnection[]>([]);
  const [selectedVercelConnID, setSelectedVercelConnID] = useState<string>(initialConfig?.vercelConnectionID || "__new__");
  const [credentialError, setCredentialError] = useState<string | null>(null);

  const [config, setConfig] = useState<RunConfig>({
    projectPath: scan.projectPath,
    // Settings > Default Runtime overrides auto-detection when available.
    runtime: (() => {
      const pref = localStorage.getItem("lc-default-runtime") as "auto" | "node" | "bun" | null;
      if (pref === "node") return "node";
      if (pref === "bun" && scan.hasBun) return "bun";
      return scan.hasBun ? "bun" : "node";
    })(),
    scriptName: scan.devCommand || "dev",
    port: scan.defaultPort || 3000,
    memoryMB: Math.min(1024, 4096),
    cpuCores: 2,
    vercelSync: false,
    vercelToken: "",
    vercelProject: "",
    vercelTeam: "",
    vercelEnvKey: "NEXT_PUBLIC_API_URL",
    tunnelMode: "ephemeral",
    cfToken: "",
    cfAccount: "",
    cfDomain: "",
    cfTunnelName: "",
    ...initialConfig,
  });

  useEffect(() => {
    GetSystemInfo().then((info: any) => {
      if (info?.totalRamMB) setSystemRAM(info.totalRamMB);
      if (info?.cpuCores) setCpuMax(info.cpuCores);
    }).catch(() => {});

    LoadConfig().then((cfg: any) => {
      if (cfg?.defaultRunConfig) {
        const d = cfg.defaultRunConfig;
        setConfig((prev) => ({
          ...prev,
          memoryMB: initialConfig?.memoryMB ?? d.memoryMB ?? prev.memoryMB,
          cpuCores: initialConfig?.cpuCores ?? d.cpuCores ?? prev.cpuCores,
          tunnelMode: initialConfig?.tunnelMode ?? (d.tunnelMode as any) ?? prev.tunnelMode,
        }));
      }
    }).catch(() => {});

    ListConnections().then((conns) => {
      const cfs = (conns || []).filter((c) => c.provider === "cloudflare");
      setCfConnections(cfs);
      if (!initialConfig?.cfConnectionID && cfs.length > 0) setSelectedCfConnID(cfs[0].connectionID);

      const vcs = (conns || []).filter((c) => c.provider === "vercel");
      setVercelConnections(vcs);
      if (!initialConfig?.vercelConnectionID && vcs.length > 0) setSelectedVercelConnID(vcs[0].connectionID);
    }).catch(() => {});
  }, []);

  const update = (partial: Partial<RunConfig>) => {
    setConfig((prev) => ({ ...prev, ...partial }));
  };

  // Loud port validation: never silently rewrite what the user typed.
  const handlePortChange = (raw: string) => {
    const val = parseInt(raw, 10);
    if (isNaN(val) || val < 1025 || val > 65535) {
      setPortInvalid(true);
      return;
    }
    setPortInvalid(false);
    setPortConflict(null);
    update({ port: val });
  };

  // Collision check against running projects and the OS, debounced.
  useEffect(() => {
    if (portInvalid || config.port < 1025 || config.port > 65535) return;
    const timer = setTimeout(async () => {
      try {
        const list = await ListProjects();
        const takenByProject = list.some(
          (p) =>
            p.port === config.port &&
            p.projectID !== scan.projectPath &&
            (p.status === "running" || p.status === "launching"),
        );
        const busyOS = await IsPortBusy(config.port);
        if (!takenByProject && !busyOS) {
          setPortConflict(null);
          return;
        }
        // Suggest the next free port above the conflicted one.
        for (let cand = config.port + 1; cand <= config.port + 20; cand++) {
          const stillTaken =
            list.some((p) => p.port === cand && (p.status === "running" || p.status === "launching")) ||
            (await IsPortBusy(cand));
          if (!stillTaken) {
            setPortConflict(cand);
            return;
          }
        }
        setPortConflict(config.port + 1);
      } catch {
        setPortConflict(null);
      }
    }, 350);
    return () => clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [config.port, portInvalid]);

  const cfIncomplete =
    config.tunnelMode === "permanent" &&
    (!config.cfDomain.trim() || (selectedCfConnID === "__new__" && !config.cfToken.trim()));
  const vercelIncomplete =
    config.vercelSync &&
    (!config.vercelProject.trim() ||
      (selectedVercelConnID === "__new__" && !config.vercelToken.trim()));
  const goLiveDisabled = portInvalid || cfIncomplete || vercelIncomplete;

  const handleGoLive = async () => {
    setCredentialError(null);
    let cfConnID = selectedCfConnID;
    let vercelConnID = selectedVercelConnID;

    // Persist credentials if new ones entered
    try {
      if (config.tunnelMode === "permanent" && selectedCfConnID === "__new__" && config.cfToken.trim()) {
        const conn = await ConnectProvider("cloudflare", config.cfToken.trim(), "secure");
        cfConnID = conn.connectionID;
      }
      if (config.vercelSync && selectedVercelConnID === "__new__" && config.vercelToken.trim()) {
        const conn = await ConnectProvider("vercel", config.vercelToken.trim(), "secure");
        vercelConnID = conn.connectionID;
      }
      update({ cfToken: "", vercelToken: "" });
    } catch (err: any) {
      // Starting without a persisted credential leaves a project that can
      // never publish. Keep the modal open and explain the recoverable action.
      setCredentialError(err?.message || String(err));
      return;
    }

    onGoLive({
      ...config,
      // The backend only needs the generated connection IDs. Do not carry raw
      // provider tokens into the launch state after they have been stored.
      cfToken: "",
      vercelToken: "",
      cfConnectionID: cfConnID !== "__new__" ? cfConnID : undefined,
      vercelConnectionID: vercelConnID !== "__new__" ? vercelConnID : undefined,
    });
  };

  const scripts = scan.scripts ? Object.entries(scan.scripts) : [];
  const frameworkBadge = scan.framework !== "unknown" ? scan.framework : null;

  return (
    <div className="space-y-5 [overflow-wrap:anywhere]">
        <div>
          <div className="flex flex-wrap items-center gap-3">
            <h2 className="text-[26px] font-semibold tracking-tight">{scan.name || t.untitled}</h2>
            {frameworkBadge && <span className="rounded-md bg-accent/10 px-2 py-1 text-xs font-medium text-accent">{frameworkBadge}</span>}
          </div>
          <p className="mt-1 font-mono text-xs text-muted">{scan.projectPath}</p>
        </div>
        <div className="flex items-start gap-2 rounded-lg border border-warn/30 bg-warn/10 p-3">
          <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warn" aria-hidden />
          <p className="text-xs leading-relaxed text-warn-fg">
            {t.scriptTrustNotice}
          </p>
        </div>

        {/* Grid: Left settings / Right integrations */}
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
          {/* Left Column */}
          <div className="min-w-0 space-y-4 rounded-xl border border-line bg-bg p-4">
            <h3 className="flex items-center gap-2 text-sm font-semibold"><Terminal size={16} aria-hidden className="text-accent" />{lang === "id" ? "Server lokal" : "Local server"}<span className="ml-auto font-mono text-xs text-muted">{config.runtime}</span></h3>
            <div>
              <label htmlFor="setup-script" className="block text-xs font-medium text-muted mb-1.5">
                {t.devScript}
              </label>
              <select id="setup-script"
                value={config.scriptName}
                onChange={(e) => update({ scriptName: e.target.value })}
                className="h-10 min-w-0 w-full bg-surface border border-line rounded-lg px-3 py-2 text-sm font-mono text-fg outline-none focus:border-accent transition-colors"
              >
                {scripts.map(([key, val]) => (
                  <option key={key} value={key} className="bg-surface">
                    {key} ({val})
                  </option>
                ))}
              </select>
            </div>

            {/* Port Input */}
            <div>
              <label htmlFor="setup-port" className="block text-xs font-medium text-muted mb-1.5">
                {t.portLabel}
              </label>
              <input id="setup-port"
                type="number"
                min={1025}
                max={65535}
                value={config.port}
                onChange={(e) => handlePortChange(e.target.value)}
                onKeyDown={(e) => e.key === "Enter" && !goLiveDisabled && handleGoLive()}
                aria-invalid={portInvalid || portConflict !== null}
                className={`h-10 min-w-0 w-full bg-surface border rounded-lg px-3 py-2 text-sm font-mono text-fg outline-none transition-colors ${
                  portInvalid || portConflict !== null
                    ? "border-bad"
                    : "border-line focus:border-accent"
                }`}
              />
              {portInvalid && (
                <p className="mt-1 text-xs text-bad" role="alert">
                  {t.portRangeError}
                </p>
              )}
              {!portInvalid && portConflict !== null && (
                <div className="mt-1 flex items-center gap-2" role="alert">
                  <p className="text-xs text-warn">
                    {t.portInUseSuggest(config.port, portConflict)}
                  </p>
                  <button
                    type="button"
                    onClick={() => {
                      setPortInvalid(false);
                      update({ port: portConflict });
                      setPortConflict(null);
                    }}
                    className="cursor-pointer rounded border border-warn/40 bg-warn/10 px-2 py-0.5 font-mono text-xs font-bold text-warn-fg hover:bg-warn/20"
                  >
                    → {portConflict}
                  </button>
                </div>
              )}
            </div>

            {/* RAM Slider */}
            <div>
              <div className="flex justify-between items-center mb-1.5">
                <label htmlFor="setup-memory" className="text-xs font-medium text-muted flex items-center gap-1">
                  <HardDrive className="w-3 h-3" />
                  {t.memoryLimit}
                </label>
                <span className="text-xs font-bold font-mono text-accent">
                  {config.memoryMB} MB
                </span>
              </div>
              <input id="setup-memory"
                type="range"
                min={128}
                max={Math.min(systemRAM, 8192)}
                step={128}
                value={config.memoryMB}
                onChange={(e) => update({ memoryMB: parseInt(e.target.value) })}
                className="w-full h-5 cursor-pointer accent-accent"
              />
              <div className="flex justify-between text-xs text-muted font-mono mt-1">
                <span>128 MB</span>
                <span>{Math.min(systemRAM, 8192)} MB</span>
              </div>
            </div>

            {/* CPU Cores */}
            <div>
              <label className="text-xs font-medium text-muted mb-1.5 flex items-center gap-1">
                <Cpu className="w-3 h-3" />
                {t.cpuCores}
              </label>
              <div className="flex gap-2">
                {Array.from({ length: Math.min(cpuMax, 8) }, (_, i) => i + 1).map(
                  (cores) => (
                    <button
                      key={cores}
                      aria-pressed={config.cpuCores === cores}
                      type="button"
                      onClick={() => update({ cpuCores: cores })}
                      className={`h-10 flex-1 text-[13px] font-mono rounded-lg border font-semibold transition-colors cursor-pointer ${
                        config.cpuCores === cores
                          ? "bg-accent/10 text-accent border-accent/40"
                          : "bg-surface text-muted border-line hover:border-line-strong"
                      }`}
                    >
                      {cores}
                    </button>
                  )
                )}
              </div>
            </div>
          </div>

          {/* Right Column */}
          <div className="min-w-0 space-y-4 rounded-xl border border-line bg-bg p-4">
            <h3 className="flex items-center gap-2 text-sm font-semibold"><Globe size={16} aria-hidden className="text-accent" />{lang === "id" ? "Akses publik" : "Public access"}</h3>
            <div>
              <label htmlFor="setup-tunnel" className="text-xs font-medium text-muted mb-1.5 flex items-center gap-1">
                {t.tunnelMode}
              </label>
              <select id="setup-tunnel"
                value={config.tunnelMode}
                onChange={(e) => update({ tunnelMode: e.target.value as "ephemeral" | "permanent" })}
                className="h-10 min-w-0 w-full bg-surface border border-line rounded-lg px-3 py-2 text-sm font-mono text-fg outline-none focus:border-accent transition-colors"
              >
                <option value="ephemeral" className="bg-surface">
                  {t.freeTempUrl}
                </option>
                <option value="permanent" className="bg-surface">
                  {t.customDomain}
                </option>
              </select>
              {config.tunnelMode === "ephemeral" && <p className="mt-2 text-xs leading-relaxed text-muted">{lang === "id" ? "Cloudflare memberi URL publik baru setiap kali tunnel dimulai. Domain pribadi tidak diperlukan." : "Cloudflare assigns a new public URL each time the tunnel starts. No domain needed."}</p>}
            </div>

            <AnimatePresence>
              {config.tunnelMode === "permanent" && (
                <motion.div
                  initial={{ opacity: 0, height: 0 }}
                  animate={{ opacity: 1, height: "auto" }}
                  exit={{ opacity: 0, height: 0 }}
                  className="space-y-2 overflow-hidden"
                >
                  <div>
                    <label htmlFor="setup-cf" className="block text-xs font-medium text-muted mb-1">
                      Cloudflare Connection
                    </label>
                    <select id="setup-cf"
                      value={selectedCfConnID}
                      onChange={(e) => setSelectedCfConnID(e.target.value)}
                      className="h-10 min-w-0 w-full bg-surface border border-line rounded-lg px-3 py-1.5 text-[13px] text-fg outline-none focus:border-accent"
                    >
                      {cfConnections.map((c) => (
                        <option key={c.connectionID} value={c.connectionID}>
                          {c.displayName ? `${c.displayName} (${c.connectionID})` : c.connectionID}
                        </option>
                      ))}
                      <option value="__new__">+ Add new Cloudflare API Token...</option>
                    </select>
                  </div>

                  {selectedCfConnID === "__new__" && (
                    <InputField
                      type="password"
                      placeholder={t.cfTokenPh}
                      value={config.cfToken}
                      onChange={(v) => update({ cfToken: v })}
                    />
                  )}

                  <InputField
                    placeholder="Custom Hostname (e.g. api.example.com)"
                    value={config.cfDomain}
                    onChange={(v) => update({ cfDomain: v })}
                  />
                </motion.div>
              )}
            </AnimatePresence>

            {/* Vercel Sync */}
            <div className="border-t border-line pt-4">
              <div className="flex items-center justify-between">
                <label htmlFor="setup-link" className="text-xs font-medium text-muted flex items-center gap-1.5">
                  <Database className="w-3.5 h-3.5" />
                  {t.vercelSync}
                </label>
                <input id="setup-link"
                  type="checkbox"
                  className="size-4 accent-accent cursor-pointer"
                  checked={config.vercelSync}
                  onChange={(e) => update({ vercelSync: e.target.checked })}
                />
              </div>

              <p className="mt-2 text-xs leading-relaxed text-muted">{lang === "id" ? "Hubungkan frontend sekarang. Aktifkan penerapan otomatis di pengaturan proyek setelah server berjalan." : "Link a frontend now. Turn on automatic deployments in the project after launch."}</p>
              <AnimatePresence>
                {config.vercelSync && (
                  <motion.div
                    initial={{ opacity: 0, height: 0 }}
                    animate={{ opacity: 1, height: "auto" }}
                    exit={{ opacity: 0, height: 0 }}
                    className="mt-3 space-y-2 overflow-hidden"
                  >
                    <div>
                      <label htmlFor="setup-vercel" className="block text-xs font-medium text-muted mb-1">
                        Vercel Connection
                      </label>
                      <select id="setup-vercel"
                        value={selectedVercelConnID}
                        onChange={(e) => setSelectedVercelConnID(e.target.value)}
                        className="h-10 min-w-0 w-full bg-surface border border-line rounded-lg px-3 py-1.5 text-[13px] text-fg outline-none focus:border-accent"
                      >
                        {vercelConnections.map((c) => (
                          <option key={c.connectionID} value={c.connectionID}>
                            {c.displayName ? `${c.displayName} (${c.connectionID})` : c.connectionID}
                          </option>
                        ))}
                        <option value="__new__">+ Add new Vercel API Token...</option>
                      </select>
                    </div>

                    {selectedVercelConnID === "__new__" && (
                      <InputField
                        type="password"
                        placeholder={t.vercelTokenPh}
                        value={config.vercelToken}
                        onChange={(v) => update({ vercelToken: v })}
                      />
                    )}
                    <InputField
                      placeholder={t.projectIdPh}
                      value={config.vercelProject}
                      onChange={(v) => update({ vercelProject: v })}
                    />
                    <InputField
                      placeholder={t.teamIdPh}
                      value={config.vercelTeam}
                      onChange={(v) => update({ vercelTeam: v })}
                    />
                    <InputField
                      placeholder={t.envKeyPh}
                      value={config.vercelEnvKey}
                      onChange={(v) => update({ vercelEnvKey: v })}
                    />
                  </motion.div>
                )}
              </AnimatePresence>
            </div>
          </div>
        </div>

        {/* GO LIVE */}
        <motion.button
          onClick={handleGoLive}
          disabled={goLiveDisabled}
          whileHover={goLiveDisabled ? undefined : { scale: 1.005 }}
          whileTap={goLiveDisabled ? undefined : { scale: 0.98 }}
          aria-disabled={goLiveDisabled}
          title={
            cfIncomplete
              ? t.fillCfFields
              : vercelIncomplete
                ? "Enter a Vercel project and connection before starting"
                : undefined
          }
          className="flex h-10 w-full cursor-pointer items-center justify-center gap-2 rounded-lg bg-accent text-sm font-semibold text-on-accent transition-colors hover:bg-accent-strong disabled:cursor-not-allowed disabled:opacity-50"
        >
          <Play className="size-4 fill-current" aria-hidden />
          {t.goLive}
        </motion.button>
        {cfIncomplete && (
          <p className="mt-2 text-center text-xs text-warn-fg" role="alert">
            Custom Hostname and Cloudflare connection are required for Named Custom Domain mode.
          </p>
        )}
        {vercelIncomplete && (
          <p className="mt-2 text-center text-xs text-warn-fg" role="alert">
            Vercel Project ID and a Vercel connection are required when frontend sync is enabled.
          </p>
        )}
        {credentialError && (
          <p className="mt-2 rounded-lg border border-bad/30 bg-bad/10 p-2 text-center text-xs text-bad-fg" role="alert">
            {credentialError}
          </p>
        )}
    </div>
  );
}

function InputField({
  placeholder,
  value,
  onChange,
  type = "text",
}: {
  placeholder: string;
  value: string;
  onChange: (v: string) => void;
  type?: string;
}) {
  return (
    <label className="block space-y-1 text-xs font-medium text-muted">
      <span>{placeholder}</span>
      <input
      type={type}
      value={value}
      onChange={(e) => onChange(e.target.value)}
      className="h-10 min-w-0 w-full bg-surface border border-line rounded-lg px-3 py-1.5 text-[13px] text-fg placeholder:text-muted outline-none focus:border-accent transition-colors"
      />
    </label>
  );
}

export default ControlPanel;
