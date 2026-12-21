import { useState, useEffect } from "react";
import { motion, AnimatePresence } from "framer-motion";
import {
  Play,
  Database,
  Globe,
  ChevronDown,
  Cpu,
  HardDrive,
} from "lucide-react";
import { GetSystemInfo, LoadConfig, SaveConfig, StoreCredential, IsPortBusy, ListProjects } from "../../wailsjs/go/main/App";
import { useT } from "../i18n";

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
}

interface ControlPanelProps {
  scan: ScanResult;
  onGoLive: (config: RunConfig) => void;
}

export function ControlPanel({ scan, onGoLive }: ControlPanelProps) {
  const t = useT();
  const [systemRAM, setSystemRAM] = useState(4096);
  const [cpuMax, setCpuMax] = useState(4);
  const [portInvalid, setPortInvalid] = useState(false);
  const [portConflict, setPortConflict] = useState<number | null>(null);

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
          memoryMB: d.memoryMB || prev.memoryMB,
          cpuCores: d.cpuCores || prev.cpuCores,
          tunnelMode: (d.tunnelMode as any) || prev.tunnelMode,
        }));
      }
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
    (!config.cfToken.trim() || !config.cfAccount.trim() || !config.cfDomain.trim() || !config.cfTunnelName.trim());
  const goLiveDisabled = portInvalid || cfIncomplete;

  const handleGoLive = async () => {
    // Persist credentials
    try {
      if (config.vercelSync && config.vercelToken) {
        await StoreCredential("vercel", "token", config.vercelToken);
      }
      if (config.tunnelMode === "permanent" && config.cfToken) {
        await StoreCredential("cloudflare", "token", config.cfToken);
      }
    } catch {
      // Non-blocking
    }

    onGoLive(config);
  };

  const scripts = scan.scripts ? Object.entries(scan.scripts) : [];
  const frameworkBadge = scan.framework !== "unknown" ? scan.framework : null;

  return (
    <div className="w-full space-y-6">
        {/* Header */}
        <div className="flex items-start justify-between">
          <div>
            <h1 className="text-lg font-bold text-fg tracking-tight">
              {scan.name || "Untitled Project"}
            </h1>
            <div className="flex items-center gap-2 mt-1">
              {frameworkBadge && (
                <span className="text-[10px] font-bold font-mono uppercase tracking-wider px-2 py-0.5 rounded bg-accent/10 text-accent border border-accent/20">
                  {frameworkBadge}
                </span>
              )}
              <span className="text-[10px] font-mono text-muted">
                {scan.hasBun ? "bun" : "node"} · port {scan.defaultPort}
              </span>
            </div>
          </div>
        </div>

        {/* Grid: Left settings / Right integrations */}
        <div className="grid grid-cols-1 md:grid-cols-2 gap-5">
          {/* Left Column */}
          <div className="space-y-4">
            {/* Script Selector */}
            <div>
              <label className="block text-[10px] font-bold text-muted uppercase tracking-wider font-mono mb-1.5">
                <ChevronDown className="w-3 h-3 inline mr-1" />
                {t.devScript}
              </label>
              <select
                value={config.scriptName}
                onChange={(e) => update({ scriptName: e.target.value })}
                className="w-full bg-surface border border-line rounded-lg px-3 py-2 text-sm font-mono text-fg outline-none focus:border-accent transition-colors"
              >
                {scripts.map(([key, val]) => (
                  <option key={key} value={key} className="bg-surface">
                    {key} <span className="text-muted">({val})</span>
                  </option>
                ))}
              </select>
            </div>

            {/* Port Input */}
            <div>
              <label className="block text-[10px] font-bold text-muted uppercase tracking-wider font-mono mb-1.5">
                {t.portLabel}
              </label>
              <input
                type="number"
                min={1025}
                max={65535}
                value={config.port}
                onChange={(e) => handlePortChange(e.target.value)}
                onKeyDown={(e) => e.key === "Enter" && !goLiveDisabled && handleGoLive()}
                aria-invalid={portInvalid || portConflict !== null}
                className={`w-full bg-surface border rounded-lg px-3 py-2 text-sm font-mono text-fg outline-none transition-colors ${
                  portInvalid || portConflict !== null
                    ? "border-bad"
                    : "border-line focus:border-accent"
                }`}
              />
              {portInvalid && (
                <p className="mt-1 text-[10px] font-mono text-bad" role="alert">
                  {t.portRangeError}
                </p>
              )}
              {!portInvalid && portConflict !== null && (
                <div className="mt-1 flex items-center gap-2" role="alert">
                  <p className="text-[10px] font-mono text-warn">
                    {t.portInUseSuggest(config.port, portConflict)}
                  </p>
                  <button
                    type="button"
                    onClick={() => {
                      setPortInvalid(false);
                      update({ port: portConflict });
                      setPortConflict(null);
                    }}
                    className="cursor-pointer rounded border border-warn/40 bg-warn/10 px-2 py-0.5 font-mono text-[10px] font-bold text-warn-fg hover:bg-warn/20"
                  >
                    → {portConflict}
                  </button>
                </div>
              )}
            </div>

            {/* RAM Slider */}
            <div>
              <div className="flex justify-between items-center mb-1.5">
                <label className="text-[10px] font-bold text-muted uppercase tracking-wider font-mono flex items-center gap-1">
                  <HardDrive className="w-3 h-3" />
                  Memory Limit
                </label>
                <span className="text-xs font-bold font-mono text-accent">
                  {config.memoryMB} MB
                </span>
              </div>
              <input
                type="range"
                min={128}
                max={Math.min(systemRAM, 8192)}
                step={128}
                value={config.memoryMB}
                onChange={(e) => update({ memoryMB: parseInt(e.target.value) })}
                className="w-full h-1.5 bg-line rounded-lg appearance-none cursor-pointer accent-accent"
              />
              <div className="flex justify-between text-[9px] text-faint font-mono mt-1">
                <span>128 MB</span>
                <span>{Math.min(systemRAM, 8192)} MB</span>
              </div>
            </div>

            {/* CPU Cores */}
            <div>
              <label className="block text-[10px] font-bold text-muted uppercase tracking-wider font-mono mb-1.5 flex items-center gap-1">
                <Cpu className="w-3 h-3" />
                CPU Cores
              </label>
              <div className="flex gap-2">
                {Array.from({ length: Math.min(cpuMax, 8) }, (_, i) => i + 1).map(
                  (cores) => (
                    <button
                      key={cores}
                      type="button"
                      onClick={() => update({ cpuCores: cores })}
                      className={`flex-1 py-2 text-xs font-mono rounded-lg border font-bold transition-all cursor-pointer ${
                        config.cpuCores === cores
                          ? "bg-accent/10 text-accent border-accent/40"
                          : "bg-surface text-faint border-line hover:border-line-strong"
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
          <div className="space-y-4">
            {/* Tunnel Mode */}
            <div>
              <label className="block text-[10px] font-bold text-muted uppercase tracking-wider font-mono mb-1.5 flex items-center gap-1">
                <Globe className="w-3 h-3" />
                Tunnel Mode
              </label>
              <select
                value={config.tunnelMode}
                onChange={(e) => update({ tunnelMode: e.target.value as "ephemeral" | "permanent" })}
                className="w-full bg-surface border border-line rounded-lg px-3 py-2 text-sm font-mono text-fg outline-none focus:border-accent transition-colors"
              >
                <option value="ephemeral" className="bg-surface">
                  {t.freeTempUrl}
                </option>
                <option value="permanent" className="bg-surface">
                  {t.customDomain}
                </option>
              </select>
            </div>

            <AnimatePresence>
              {config.tunnelMode === "permanent" && (
                <motion.div
                  initial={{ opacity: 0, height: 0 }}
                  animate={{ opacity: 1, height: "auto" }}
                  exit={{ opacity: 0, height: 0 }}
                  className="space-y-2 overflow-hidden"
                >
                  <InputField
                    type="password"
                    placeholder={t.cfTokenPh}
                    value={config.cfToken}
                    onChange={(v) => update({ cfToken: v })}
                  />
                  <InputField
                    placeholder={t.accountPh}
                    value={config.cfAccount}
                    onChange={(v) => update({ cfAccount: v })}
                  />
                  <InputField
                    placeholder={t.tunnelNamePh}
                    value={config.cfTunnelName}
                    onChange={(v) => update({ cfTunnelName: v })}
                  />
                  <InputField
                    placeholder={t.domainPh}
                    value={config.cfDomain}
                    onChange={(v) => update({ cfDomain: v })}
                  />
                </motion.div>
              )}
            </AnimatePresence>

            {/* Vercel Sync */}
            <div className="border border-line rounded-xl p-3 bg-surface/40">
              <div className="flex items-center justify-between">
                <label className="text-[10px] font-bold text-muted uppercase tracking-wider font-mono flex items-center gap-1.5">
                  <Database className="w-3.5 h-3.5" />
                  {t.vercelSync}
                </label>
                <input
                  type="checkbox"
                  className="h-3.5 w-3.5 accent-accent cursor-pointer"
                  checked={config.vercelSync}
                  onChange={(e) => update({ vercelSync: e.target.checked })}
                />
              </div>

              <AnimatePresence>
                {config.vercelSync && (
                  <motion.div
                    initial={{ opacity: 0, height: 0 }}
                    animate={{ opacity: 1, height: "auto" }}
                    exit={{ opacity: 0, height: 0 }}
                    className="mt-3 space-y-2 overflow-hidden"
                  >
                    <InputField
                      type="password"
                      placeholder={t.vercelTokenPh}
                      value={config.vercelToken}
                      onChange={(v) => update({ vercelToken: v })}
                    />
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
          title={cfIncomplete ? t.fillCfFields : undefined}
          className={`w-full py-3 rounded-xl text-sm font-bold font-mono tracking-wide text-white transition-all flex items-center justify-center gap-2 border ${
            goLiveDisabled
              ? "bg-ok/30 border-ok/10 cursor-not-allowed opacity-60"
              : "bg-ok hover:bg-ok/80 border-ok/20 cursor-pointer"
          }`}
        >
          <Play className="w-4 h-4 fill-current" />
          GO LIVE
        </motion.button>
        {cfIncomplete && (
          <p className="mt-2 text-center text-[10px] font-mono text-warn" role="alert">
            {t.fillCfFields}: Token · Account ID · Domain · {t.tunnelNamePh}.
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
    <input
      type={type}
      placeholder={placeholder}
      value={value}
      onChange={(e) => onChange(e.target.value)}
      className="w-full bg-surface border border-line rounded-lg px-3 py-1.5 text-xs font-mono text-fg placeholder-faint outline-none focus:border-accent transition-colors"
    />
  );
}

export default ControlPanel;
