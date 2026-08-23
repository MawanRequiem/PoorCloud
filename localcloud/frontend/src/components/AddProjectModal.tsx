import { useState, useEffect, useRef } from "react";
import { motion, AnimatePresence } from "framer-motion";
import { X } from "lucide-react";
import { DropZone } from "../screens/DropZone";
import { ControlPanel } from "../screens/ControlPanel";
import { Launching } from "../screens/Launching";
import type { ScanResult, RunConfig } from "../types";
import { StartProject } from "../../wailsjs/go/main/App";
import { waitForEvent, waitForPort } from "../lib/probe";
import { useT } from "../i18n";

type Step = "dropzone" | "control" | "launching";

type LaunchState =
  | { kind: "starting" }
  | { kind: "server-up"; port: number }
  | { kind: "tunnel-wait"; port: number }
  | { kind: "done"; port: number }
  | { kind: "failed"; reason: string };

interface AddProjectModalProps {
  open: boolean;
  /** Registers + starts the project. Returns the projectID, or null on failure. */
  onComplete: (scan: ScanResult, config: RunConfig) => Promise<string | null>;
  onClose: () => void;
}

export const AddProjectModal: React.FC<AddProjectModalProps> = ({
  open,
  onComplete,
  onClose,
}) => {
  const t = useT();
  const [step, setStep] = useState<Step>("dropzone");
  const [scanResult, setScanResult] = useState<ScanResult | null>(null);
  const [runConfig, setRunConfig] = useState<RunConfig | null>(null);
  const [launch, setLaunch] = useState<LaunchState>({ kind: "starting" });
  const projectIDRef = useRef<string | null>(null);
  const launchSeqRef = useRef(0);

  useEffect(() => {
    if (!open) {
      setStep("dropzone");
      setScanResult(null);
      setRunConfig(null);
      setLaunch({ kind: "starting" });
      projectIDRef.current = null;
    }
  }, [open]);

  const handleScanned = (result: ScanResult) => {
    setScanResult(result);
    setStep("control");
  };

  const view = {
    serverStarting: launch.kind === "starting",
    serverReady:
      launch.kind === "server-up" ||
      launch.kind === "tunnel-wait" ||
      launch.kind === "done",
    tunnelConnecting: launch.kind === "tunnel-wait",
    tunnelReady: launch.kind === "done",
  };
  const failedReason = launch.kind === "failed" ? launch.reason : "";
  // Block accidental dismissal while a launch is in flight.
  const launchInFlight =
    step === "launching" &&
    (launch.kind === "starting" ||
      launch.kind === "server-up" ||
      launch.kind === "tunnel-wait");
  // Esc dismisses, but never while a launch is running.
  useEffect(() => {
    if (!open || launchInFlight) return;
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, launchInFlight, onClose]);

  /** Drives one launch attempt end-to-end against an already-known projectID. */
  async function driveLaunch(projectID: string, config: RunConfig) {
    const seq = ++launchSeqRef.current;
    const stale = () => seq !== launchSeqRef.current;
    projectIDRef.current = projectID;

    try {
      setLaunch({ kind: "starting" });

      await waitForEvent<{ projectID: string }>(
        "process-started",
        (d) => d.projectID === projectID,
        20000,
      );
      if (stale()) return;
      setLaunch({ kind: "server-up", port: config.port });

      await waitForPort(config.port);
      if (stale()) return;
      setLaunch({ kind: "tunnel-wait", port: config.port });

      await waitForEvent<{ projectID: string; status: string; error: string }>(
        "tunnel-status",
        (d) =>
          d.projectID === projectID &&
          (d.status === "CONNECTED" || d.status === "FAILED"),
        90000,
      ).then((d) => {
        if (d.status === "FAILED") throw new Error(d.error || "tunnel FAILED");
      });

      if (stale()) return;
      setLaunch({ kind: "done", port: config.port });
      setTimeout(() => {
        if (seq === launchSeqRef.current) onClose();
      }, 1200);
    } catch (err) {
      if (stale()) return;
      const raw = err instanceof Error ? err.message : String(err);
      setLaunch({ kind: "failed", reason: raw === "timeout" ? "timeout" : raw });
    }
  }

  const handleGoLive = (config: RunConfig) => {
    if (!scanResult) return;
    setRunConfig(config);
    setStep("launching");

    const seqAtStart = launchSeqRef.current;
    onComplete(scanResult, config).then((projectID) => {
      if (seqAtStart !== launchSeqRef.current) return;
      if (!projectID) {
        setLaunch({
          kind: "failed",
          reason: t.startFailToast,
        });
        return;
      }
      driveLaunch(projectID, config);
    });
  };

  const handleRetry = () => {
    const id = projectIDRef.current;
    if (!id || !runConfig) return;
    // The project is already registered; start it again.
    StartProject(id)
      .then(() => driveLaunch(id, runConfig))
      .catch((err) => setLaunch({ kind: "failed", reason: String(err) }));
  };

  const handleBackdropClick = (e: React.MouseEvent) => {
    if (e.target === e.currentTarget && !launchInFlight) {
      onClose();
    }
  };

  return (
    <AnimatePresence>
      {open && (
        <motion.div
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          className="fixed inset-0 z-50 flex items-center justify-center bg-bg/80 p-4 backdrop-blur-sm"
          onClick={handleBackdropClick}
        >
          <motion.div
            initial={{ opacity: 0, scale: 0.96, y: 20 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            exit={{ opacity: 0, scale: 0.96, y: 20 }}
            transition={{ duration: 0.2, ease: "easeOut" }}
            className="max-h-[90vh] w-full max-w-3xl overflow-y-auto"
            role="dialog"
            aria-modal="true"
          >
            <div className="relative rounded-xl border border-line bg-surface/60 p-6 backdrop-blur-md">
              {!launchInFlight && (
                <button
                  onClick={onClose}
                  aria-label={t.close}
                  className="absolute right-4 top-4 z-10 cursor-pointer rounded-lg p-1.5 text-muted transition-all hover:bg-line/40 hover:text-fg"
                >
                  <X className="h-4 w-4" aria-hidden />
                </button>
              )}

              {/* Step indicator */}
              <div className="mb-6 flex items-center justify-center gap-2">
                {["dropzone", "control", "launching"].map((s, i) => (
                  <div key={s} className="flex items-center gap-2">
                    <div
                      className={`flex h-5 w-5 items-center justify-center rounded-full font-mono text-[9px] font-bold transition-all ${
                        step === s
                          ? "bg-accent text-white"
                          : step > s || (step === "launching" && s === "dropzone")
                            ? "bg-ok text-white"
                            : "bg-line text-faint"
                      }`}
                      aria-current={step === s ? "step" : undefined}
                    >
                      {step > s || (step === "launching" && s === "dropzone")
                        ? "✓"
                        : i + 1}
                    </div>
                    {i < 2 && <div className="h-px w-8 bg-line" />}
                  </div>
                ))}
              </div>

              <AnimatePresence mode="wait">
                {step === "dropzone" && (
                  <motion.div
                    key="dropzone"
                    initial={{ opacity: 0, x: 20 }}
                    animate={{ opacity: 1, x: 0 }}
                    exit={{ opacity: 0, x: -20 }}
                    transition={{ duration: 0.15 }}
                  >
                    <DropZone onScanned={handleScanned} />
                  </motion.div>
                )}

                {step === "control" && scanResult && (
                  <motion.div
                    key="control"
                    initial={{ opacity: 0, x: 20 }}
                    animate={{ opacity: 1, x: 0 }}
                    exit={{ opacity: 0, x: -20 }}
                    transition={{ duration: 0.15 }}
                  >
                    <ControlPanel scan={scanResult} onGoLive={handleGoLive} />
                  </motion.div>
                )}

                {step === "launching" && runConfig && (
                  <motion.div
                    key="launching"
                    initial={{ opacity: 0, x: 20 }}
                    animate={{ opacity: 1, x: 0 }}
                    exit={{ opacity: 0, x: -20 }}
                    transition={{ duration: 0.15 }}
                  >
                    <Launching
                      view={view}
                      failedReason={failedReason}
                      onRetry={handleRetry}
                      onCancel={onClose}
                    />
                  </motion.div>
                )}
              </AnimatePresence>
            </div>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>
  );
};

export default AddProjectModal;
