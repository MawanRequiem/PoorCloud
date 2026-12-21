import { useState, useEffect } from "react";
import { motion, AnimatePresence } from "framer-motion";
import { X, HardDrive, Cpu, Globe, Save, Sun, Moon, Monitor, Bell, Box, Info } from "lucide-react";
import { GetSystemInfo, LoadConfig, SaveConfig } from "../../wailsjs/go/main/App";
import { BrowserOpenURL } from "../../wailsjs/runtime/runtime";
import { useLang, useT } from "../i18n";
import { useTheme, type Theme } from "../theme";

interface SettingsPanelProps {
  open: boolean;
  onClose: () => void;
}

const APP_VERSION = "0.1.0-dev";
const REPO_URL = "https://github.com/MawanRequiem/PoorCloud";

function SectionTitle({ icon: Icon, children }: { icon: typeof Globe; children: React.ReactNode }) {
  return (
    <h3 className="mb-3 flex items-center gap-1.5 text-[10px] font-bold uppercase tracking-wider font-mono text-faint">
      <Icon className="h-3 w-3" aria-hidden />
      {children}
    </h3>
  );
}

export const SettingsPanel: React.FC<SettingsPanelProps> = ({ open, onClose }) => {
  const t = useT();
  const { lang, setLang } = useLang();
  const { theme, setTheme } = useTheme();
  const [systemRAM, setSystemRAM] = useState(4096);
  const [cpuMax, setCpuMax] = useState(4);

  const [defaultMem, setDefaultMem] = useState(1024);
  const [defaultCPU, setDefaultCPU] = useState(2);
  const [defaultTunnelMode, setDefaultTunnelMode] = useState<"ephemeral" | "permanent">("ephemeral");
  const [cloudflaredPath, setCloudflaredPath] = useState("");
  const [defaultRuntime, setDefaultRuntime] = useState<"auto" | "node" | "bun">(
    () => (localStorage.getItem("lc-default-runtime") as "auto" | "node" | "bun") || "auto",
  );
  const [notifyTunnel, setNotifyTunnel] = useState(() => localStorage.getItem("lc-notify-tunnel") !== "false");
  const [notifyCrash, setNotifyCrash] = useState(() => localStorage.getItem("lc-notify-crash") !== "false");
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    if (!open) return;
    // Esc closes the drawer.
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  useEffect(() => {
    if (!open) return;

    GetSystemInfo().then((info: any) => {
      if (info?.totalRamMB) setSystemRAM(info.totalRamMB);
      if (info?.cpuCores) setCpuMax(info.cpuCores);
    }).catch(() => {});

    LoadConfig().then((cfg: any) => {
      if (cfg?.cloudflaredPath) setCloudflaredPath(cfg.cloudflaredPath);
      if (cfg?.defaultRunConfig) {
        const d = cfg.defaultRunConfig;
        if (d.memoryMB) setDefaultMem(d.memoryMB);
        if (d.cpuCores) setDefaultCPU(d.cpuCores);
        if (d.tunnelMode) setDefaultTunnelMode(d.tunnelMode);
        if (d.cloudflaredPath) setCloudflaredPath(d.cloudflaredPath);
      }
    }).catch(() => {});
  }, [open]);

  useEffect(() => {
    localStorage.setItem("lc-default-runtime", defaultRuntime);
  }, [defaultRuntime]);

  useEffect(() => {
    localStorage.setItem("lc-notify-tunnel", String(notifyTunnel));
  }, [notifyTunnel]);

  useEffect(() => {
    localStorage.setItem("lc-notify-crash", String(notifyCrash));
  }, [notifyCrash]);

  const handleSave = async () => {
    try {
      const current = await LoadConfig().catch(() => ({} as any));
      const prevDefaults = current?.defaultRunConfig ?? {};
      await SaveConfig({
        ...current,
        cloudflaredPath: cloudflaredPath.trim(),
        defaultRunConfig: {
          // Preserve fields the user cannot edit here instead of
          // overwriting them with placeholder values.
          scriptName: prevDefaults.scriptName ?? "",
          port: prevDefaults.port ?? 3000,
          memoryMB: defaultMem,
          cpuCores: defaultCPU,
          vercelSync: prevDefaults.vercelSync ?? false,
          vercelEnvKey: prevDefaults.vercelEnvKey ?? "NEXT_PUBLIC_API_URL",
          tunnelMode: defaultTunnelMode,
          cloudflaredPath: cloudflaredPath.trim(),
        },
      });
      setSaved(true);
      setTimeout(() => setSaved(false), 2000);
    } catch {
      // Non-blocking
    }
  };

  const THEMES: { value: Theme; label: string; icon: typeof Sun }[] = [
    { value: "dark", label: t.themeDark, icon: Moon },
    { value: "light", label: t.themeLight, icon: Sun },
    { value: "system", label: t.themeSystem, icon: Monitor },
  ];

  const Toggle = ({
    checked,
    onChange,
    label,
  }: {
    checked: boolean;
    onChange: (v: boolean) => void;
    label: string;
  }) => (
    <label className="flex cursor-pointer items-center justify-between gap-3 py-1">
      <span className="text-xs text-fg">{label}</span>
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        aria-label={label}
        onClick={() => onChange(!checked)}
        className={`relative h-5 w-9 shrink-0 rounded-full transition-colors ${
          checked ? "bg-accent" : "bg-line-strong"
        }`}
      >
        <span
          className={`absolute top-0.5 h-4 w-4 rounded-full bg-white shadow transition-all ${
            checked ? "left-[18px]" : "left-0.5"
          }`}
        />
      </button>
    </label>
  );

  return (
    <AnimatePresence>
      {open && (
        <motion.div
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          className="fixed inset-0 z-40 flex justify-end bg-bg/80 backdrop-blur-sm"
          onClick={(e) => e.target === e.currentTarget && onClose()}
        >
          <motion.div
            initial={{ x: 80, opacity: 0 }}
            animate={{ x: 0, opacity: 1 }}
            exit={{ x: 80, opacity: 0 }}
            transition={{ duration: 0.2, ease: "easeOut" }}
            role="dialog"
            aria-modal="true"
            aria-label={t.settings}
            className="w-full max-w-sm overflow-y-auto border-l border-line bg-surface p-6"
          >
            <div className="flex items-center justify-between mb-6">
              <h2 className="text-base font-bold text-fg tracking-tight">
                {t.settings}
              </h2>
              <button
                onClick={onClose}
                aria-label={t.close}
                className="cursor-pointer rounded-lg p-1.5 text-muted hover:bg-line hover:text-fg transition-all"
              >
                <X className="w-4 h-4" aria-hidden />
              </button>
            </div>

            <div className="space-y-7">
              {/* Appearance */}
              <section>
                <SectionTitle icon={Sun}>{t.appearance}</SectionTitle>

                {/* Theme */}
                <label className="mb-2 block text-[10px] font-bold uppercase tracking-wider font-mono text-muted">
                  {t.theme}
                </label>
                <div className="mb-4 flex gap-2" role="group" aria-label={t.theme}>
                  {THEMES.map(({ value, label, icon: Icon }) => (
                    <button
                      key={value}
                      onClick={() => setTheme(value)}
                      aria-pressed={theme === value}
                      title={label}
                      className={`flex flex-1 cursor-pointer flex-col items-center gap-1 rounded-lg border py-2 font-mono text-[10px] font-bold transition-all ${
                        theme === value
                          ? "border-accent/40 bg-accent/10 text-accent"
                          : "border-line bg-bg text-faint hover:border-line-strong"
                      }`}
                    >
                      <Icon className="h-3.5 w-3.5" aria-hidden />
                      {label}
                    </button>
                  ))}
                </div>

                {/* Language */}
                <label className="mb-2 block text-[10px] font-bold uppercase tracking-wider font-mono text-muted">
                  {t.language}
                </label>
                <div className="flex gap-2" role="group" aria-label={t.language}>
                  {(["id", "en"] as const).map((code) => (
                    <button
                      key={code}
                      onClick={() => setLang(code)}
                      aria-pressed={lang === code}
                      className={`flex-1 cursor-pointer rounded-lg border py-2 font-mono text-xs font-bold uppercase transition-all ${
                        lang === code
                          ? "border-accent/40 bg-accent/10 text-accent"
                          : "border-line bg-bg text-faint hover:border-line-strong"
                      }`}
                    >
                      {code === "id" ? "Indonesia" : "English"}
                    </button>
                  ))}
                </div>
              </section>

              {/* Defaults */}
              <section>
                <SectionTitle icon={Globe}>{t.defaultTunnelMode}</SectionTitle>
                <select
                  value={defaultTunnelMode}
                  onChange={(e) => setDefaultTunnelMode(e.target.value as "ephemeral" | "permanent")}
                  aria-label={t.defaultTunnelMode}
                  className="w-full cursor-pointer rounded-lg border border-line bg-bg px-3 py-2 font-mono text-sm text-fg outline-none transition-colors focus:border-accent"
                >
                  <option value="ephemeral">{t.freeTempUrl}</option>
                  <option value="permanent">{t.customDomain}</option>
                </select>

                <div className="mt-4 flex justify-between items-center mb-2">
                  <label className="flex items-center gap-1 text-[10px] font-bold uppercase tracking-wider font-mono text-muted">
                    <HardDrive className="w-3 h-3" aria-hidden />
                    {t.defaultRam}
                  </label>
                  <span className="text-xs font-bold font-mono text-accent">
                    {defaultMem} MB
                  </span>
                </div>
                <input
                  type="range"
                  min={128}
                  max={Math.min(systemRAM, 8192)}
                  step={128}
                  value={defaultMem}
                  onChange={(e) => setDefaultMem(parseInt(e.target.value))}
                  aria-label={t.defaultRam}
                  className="h-1.5 w-full cursor-pointer appearance-none rounded-lg bg-line accent-accent"
                />

                <label className="mt-4 mb-2 flex items-center gap-1 text-[10px] font-bold uppercase tracking-wider font-mono text-muted">
                  <Cpu className="w-3 h-3" aria-hidden />
                  {t.defaultCpu}
                </label>
                <div className="flex gap-2">
                  {Array.from({ length: Math.min(cpuMax, 8) }, (_, i) => i + 1).map(
                    (cores) => (
                      <button
                        key={cores}
                        type="button"
                        onClick={() => setDefaultCPU(cores)}
                        aria-pressed={defaultCPU === cores}
                        className={`flex-1 cursor-pointer rounded-lg border py-2 font-mono text-xs font-bold transition-all ${
                          defaultCPU === cores
                            ? "border-accent/40 bg-accent/10 text-accent"
                            : "border-line bg-bg text-faint hover:border-line-strong"
                        }`}
                      >
                        {cores}
                      </button>
                    ),
                  )}
                </div>

                <label className="mt-4 mb-2 block text-[10px] font-bold uppercase tracking-wider font-mono text-muted">
                  {t.cloudflaredPath}
                </label>
                <input
                  type="text"
                  value={cloudflaredPath}
                  onChange={(e) => setCloudflaredPath(e.target.value)}
                  placeholder={t.cloudflaredPathPh}
                  className="w-full rounded-lg border border-line bg-bg px-3 py-2 font-mono text-xs text-fg outline-none transition-colors focus:border-accent"
                />
              </section>

              {/* Default runtime */}
              <section>
                <SectionTitle icon={Box}>{t.defaultRuntime}</SectionTitle>
                <div className="flex gap-2" role="group" aria-label={t.defaultRuntime}>
                  {(["auto", "node", "bun"] as const).map((r) => (
                    <button
                      key={r}
                      onClick={() => setDefaultRuntime(r)}
                      aria-pressed={defaultRuntime === r}
                      className={`flex-1 cursor-pointer rounded-lg border py-2 font-mono text-xs font-bold lowercase transition-all ${
                        defaultRuntime === r
                          ? "border-accent/40 bg-accent/10 text-accent"
                          : "border-line bg-bg text-faint hover:border-line-strong"
                      }`}
                    >
                      {r === "auto" ? t.runtimeAuto : r}
                    </button>
                  ))}
                </div>
              </section>

              {/* Notifications */}
              <section>
                <SectionTitle icon={Bell}>{t.notifications}</SectionTitle>
                <Toggle checked={notifyTunnel} onChange={setNotifyTunnel} label={t.notifyTunnel} />
                <Toggle checked={notifyCrash} onChange={setNotifyCrash} label={t.notifyCrash} />
              </section>

              {/* About */}
              <section>
                <SectionTitle icon={Info}>{t.about}</SectionTitle>
                <div className="rounded-xl border border-line bg-bg/50 p-3 space-y-1.5">
                  <p className="font-mono text-[11px] text-muted">
                    {t.versionLabel}: <span className="text-fg font-bold">{APP_VERSION}</span>
                  </p>
                  <p className="font-mono text-[10px] text-faint">{t.madeWith}</p>
                  <button
                    onClick={() => BrowserOpenURL(REPO_URL)}
                    className="cursor-pointer font-mono text-[10px] text-accent hover:text-accent-strong underline-offset-2 hover:underline"
                  >
                    {t.repoLabel} ↗
                  </button>
                </div>
              </section>
            </div>

            {/* Save */}
            <div className="mt-8">
              <button
                onClick={handleSave}
                className={`flex w-full cursor-pointer items-center justify-center gap-2 rounded-xl border py-2.5 font-mono text-xs font-bold text-white transition-all ${
                  saved
                    ? "border-ok/20 bg-ok"
                    : "border-accent/20 bg-accent hover:bg-accent-strong"
                }`}
              >
                <Save className="h-3.5 w-3.5" aria-hidden />
                {saved ? t.saved : t.save}
              </button>
            </div>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>
  );
};

export default SettingsPanel;
