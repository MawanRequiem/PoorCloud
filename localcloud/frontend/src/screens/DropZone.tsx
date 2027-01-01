import { useState, useCallback, useEffect } from "react";
import { motion } from "framer-motion";
import { FolderOpen, FolderPlus, AlertCircle, Download, Loader2, RefreshCw } from "lucide-react";
import { ScanProject, DownloadBunPortable, PickDirectory } from "../../wailsjs/go/main/App";
import { EventsOn, OnFileDrop, OnFileDropOff } from "../../wailsjs/runtime/runtime";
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

interface DropZoneProps {
  onScanned: (result: ScanResult) => void;
}

export function DropZone({ onScanned }: DropZoneProps) {
  const t = useT();
  const { lang } = useLang();
  const [path, setPath] = useState("");
  const [error, setError] = useState("");
  const [shaking, setShaking] = useState(false);
  const [dragActive, setDragActive] = useState(false);
  const [scanning, setScanning] = useState(false);
  const [downloadingBun, setDownloadingBun] = useState(false);
  const [bunProgress, setBunProgress] = useState(0);
  const [lastScan, setLastScan] = useState<ScanResult | null>(null);

  const triggerShake = () => {
    setShaking(true);
    setTimeout(() => setShaking(false), 400);
  };

  const handleBrowse = async () => {
    try {
      const dir = await PickDirectory();
      if (dir) {
        setPath(dir);
        handleScan(dir);
      }
    } catch (err) {
      setError(`${t.scanFailPrefix} ${err}`);
      triggerShake();
    }
  };

  const handleScan = useCallback(async (folderPath: string) => {
    if (!folderPath.trim()) {
      setError(t.scanEmptyPath);
      triggerShake();
      return;
    }

    setError("");
    setScanning(true);

    try {
      const result = await ScanProject(folderPath.trim());
      const scanned = result as unknown as ScanResult;
      setLastScan(scanned);
      onScanned(scanned);
    } catch (err) {
      setError(`${t.scanFailPrefix} ${err}`);
      triggerShake();
    } finally {
      setScanning(false);
    }
  }, [onScanned]);

  // Wails delivers dropped files' absolute paths via its own drag-and-drop
  // pipeline (Electron-style `file.path` does not exist in the WebView).
  useEffect(() => {
    OnFileDrop((_x: number, _y: number, paths: string[]) => {
      const first = paths && paths[0];
      if (first) {
        setPath(first);
        handleScan(first);
      }
    }, true);
    return () => OnFileDropOff();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const handleDownloadBun = async () => {
    setDownloadingBun(true);
    setBunProgress(0);

    const unsub = EventsOn("bun-download-progress", (data: { percent: number }) => {
      setBunProgress(data.percent);
    });

    try {
      await DownloadBunPortable("");
      if (path) {
        const result = await ScanProject(path);
        const scanned = result as unknown as ScanResult;
        setLastScan(scanned);
        if (scanned.hasBun) {
          onScanned(scanned);
        }
      }
    } catch (err) {
      setError(`${t.bunDownloadFail} ${err}`);
    } finally {
      unsub();
      setDownloadingBun(false);
    }
  };

  return (
    <div className="w-full flex flex-col items-center gap-5 select-none">
      <div className="w-full">
        <h2 className="text-[26px] font-semibold tracking-tight">{t.addProject}</h2>
        <p className="mt-1 text-sm text-muted">{lang === "id" ? "Pilih folder berisi package.json. Periksa pengaturan sebelum menjalankan proyek." : "Choose a folder containing package.json. Review settings before anything runs."}</p>
      </div>
      <motion.div
        animate={shaking ? { x: [0, -10, 10, -10, 10, 0] } : {}}
        transition={{ duration: 0.4, ease: "easeInOut" }}
        onDragOver={(e) => {
          e.preventDefault();
          e.stopPropagation();
          setDragActive(true);
        }}
        onDragLeave={(e) => {
          e.preventDefault();
          e.stopPropagation();
          setDragActive(false);
        }}
        style={{ "--wails-drop-target": "drop" } as React.CSSProperties}
        className={`group w-full border border-dashed rounded-xl px-4 py-8 transition-colors flex flex-col items-center gap-4 ${
          error
            ? "border-bad bg-bad/5"
            : dragActive
            ? "border-accent bg-accent/10"
            : "border-line-strong hover:border-accent bg-bg"
        }`}
      >
        <div aria-hidden className="relative grid h-14 w-20 place-items-center text-accent pointer-events-none">
          <span className={`absolute h-10 w-14 rounded-lg border border-accent/40 bg-accent/10 motion-safe:transition-transform ${dragActive ? "-rotate-12 -translate-x-2" : "-rotate-6 motion-safe:group-hover:-rotate-12"}`} />
          <span className="relative grid h-10 w-14 translate-x-1 translate-y-1 place-items-center rounded-lg border border-accent/50 bg-surface motion-safe:transition-transform motion-safe:group-hover:rotate-6">
            <FolderOpen size={24} />
          </span>
        </div>
        <p className="text-center text-base font-semibold tracking-tight">{t.dropHere}</p>
        <button type="button" onClick={handleBrowse} disabled={scanning} aria-label={lang === "id" ? t.browse : "Browse for folder"}
          className="flex h-10 cursor-pointer items-center gap-2 rounded-lg bg-accent px-5 text-sm font-semibold text-on-accent hover:bg-accent-strong disabled:opacity-50">
          <FolderPlus size={16} aria-hidden /> {t.browse}
        </button>
      </motion.div>
      <div className="w-full">
        <label htmlFor="project-path" className="mb-2 block text-xs font-medium text-muted first-letter:uppercase">{t.orTypePath}</label>
        <form onSubmit={e => { e.preventDefault(); if (!scanning) handleScan(path); }} className="flex gap-2">
          <input id="project-path" type="text" value={path} onChange={e => setPath(e.target.value)} placeholder={t.pathPlaceholder}
            aria-label={lang === "id" ? "Lokasi folder proyek" : "Project folder path"}
            className="h-10 min-w-0 flex-1 rounded-lg border border-line bg-bg px-3 font-mono text-[13px] text-fg placeholder:text-muted focus:border-accent" />
          <button type="submit" disabled={scanning} className="flex h-10 cursor-pointer items-center gap-2 rounded-lg border border-line bg-raised px-4 text-sm font-medium hover:border-accent disabled:opacity-50">
            {scanning && <Loader2 size={16} className="motion-safe:animate-spin text-accent" aria-hidden />}
            {scanning ? t.scanning : t.scanBtn}
          </button>
        </form>
        {error && <p role="alert" className="mt-3 flex items-start gap-2 text-[13px] text-bad-fg [overflow-wrap:anywhere]"><AlertCircle size={16} className="mt-0.5 shrink-0" />{error}</p>}
      </div>

      {/* Runtime Warning Banner */}
      {lastScan && !lastScan.hasNode && !lastScan.hasBun && (
        <motion.div
          initial={{ opacity: 0, y: 8 }}
          animate={{ opacity: 1, y: 0 }}
          className="w-full bg-warn/10 border border-warn/30 rounded-xl p-4 flex items-start gap-3"
        >
          <AlertCircle className="w-5 h-5 text-warn shrink-0 mt-0.5" />
          <div className="flex-1 min-w-0">
            <p className="text-sm font-semibold text-warn-fg">
              {t.runtimeMissing}
            </p>
            <p className="text-[13px] text-warn-fg mt-1">
              {t.runtimeMissingBody}
            </p>
            <div className="mt-3 flex flex-wrap gap-2">
              <button
                type="button"
                onClick={handleDownloadBun}
                disabled={downloadingBun}
                className="flex items-center gap-2 px-4 h-10 bg-warn/20 hover:bg-warn/30 border border-warn/40 rounded-lg text-xs font-bold text-warn-fg transition-all cursor-pointer disabled:opacity-50"
              >
                {downloadingBun ? (
                  <>
                    <Loader2 className="w-3.5 h-3.5 motion-safe:animate-spin" />
                    {t.downloading} {bunProgress}%
                  </>
                ) : (
                  <>
                    <Download className="w-3.5 h-3.5" />
                    {t.downloadBun}
                  </>
                )}
              </button>
              <button
                type="button"
                onClick={() => path && handleScan(path)}
                disabled={downloadingBun || scanning}
                className="flex items-center gap-1.5 px-3 h-10 bg-surface hover:bg-line/40 border border-line rounded-lg text-xs font-medium text-muted transition-all cursor-pointer"
              >
                <RefreshCw className="w-3.5 h-3.5" />
                {t.retry}
              </button>
            </div>
          </div>
        </motion.div>
      )}
    </div>
  );
}

export default DropZone;
