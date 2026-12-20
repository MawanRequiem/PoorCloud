import React, { useState, useEffect, useRef, useCallback } from "react";
import { motion, AnimatePresence, MotionConfig } from "framer-motion";
import { Check, X } from "lucide-react";
import { DropZone } from "../screens/DropZone";
import { ControlPanel } from "../screens/ControlPanel";
import { Launching, type LaunchStepStates } from "../screens/Launching";
import type { ScanResult, RunConfig, ProjectState } from "../types";
import { StartProject, StopProject, GetProject, RetryPublishing } from "../../wailsjs/go/main/App";
import { EventsOn } from "../../wailsjs/runtime/runtime";
import { useDialogFocus } from "../lib/useDialogFocus";
import { useLang, useT } from "../i18n";

type Step = "dropzone" | "control" | "launching";

const stepOrder: Step[] = ["dropzone", "control", "launching"];

interface AddProjectModalProps {
  open: boolean;
  /** Registers + starts the project. Returns the projectID, or null on failure. */
  onComplete: (scan: ScanResult, config: RunConfig) => Promise<string | null>;
  onClose: () => void;
  onViewProject?: (projectID: string) => void;
}

export const AddProjectModal: React.FC<AddProjectModalProps> = ({
  open,
  onComplete,
  onClose,
  onViewProject,
}) => {
  const t = useT();
  const { lang } = useLang();
  const labels = lang === "id" ? ["Folder", "Pengaturan", "Jalankan"] : ["Folder", "Configure", "Launch"];
  const [step, setStep] = useState<Step>("dropzone");
  const [scanResult, setScanResult] = useState<ScanResult | null>(null);
  const [runConfig, setRunConfig] = useState<RunConfig | null>(null);

  // Launching state
  const [launchedProjectID, setLaunchedProjectID] = useState<string | null>(null);
  const [projectState, setProjectState] = useState<ProjectState | null>(null);
  const [failedReason, setFailedReason] = useState<string>("");
  const [isFailed, setIsFailed] = useState<boolean>(false);
  const reconcileTimerRef = useRef<number | null>(null);
  const launchTimeoutRef = useRef<number | null>(null);
  const doneTimerRef = useRef<number | null>(null);

  const cleanupTimers = useCallback(() => {
    if (reconcileTimerRef.current) {
      clearInterval(reconcileTimerRef.current);
      reconcileTimerRef.current = null;
    }
    if (launchTimeoutRef.current) {
      clearTimeout(launchTimeoutRef.current);
      launchTimeoutRef.current = null;
    }
    if (doneTimerRef.current) {
      clearTimeout(doneTimerRef.current);
      doneTimerRef.current = null;
    }
  }, []);

  useEffect(() => {
    if (!open) {
      setStep("dropzone");
      setScanResult(null);
      setRunConfig(null);
      setLaunchedProjectID(null);
      setProjectState(null);
      setFailedReason("");
      setIsFailed(false);
      cleanupTimers();
    }
  }, [open, cleanupTimers]);

  const handleScanned = (result: ScanResult) => {
    setScanResult(result);
    setStep("control");
  };

  // Reconcile current state using GetProject without full-list polling
  const reconcile = useCallback(async (projectID: string) => {
    try {
      const state = await GetProject(projectID);
      if (state) {
        setProjectState(state as unknown as ProjectState);
      }
    } catch {
      // Ignored during transient states
    }
  }, []);

  // Listen to events for the launched project ID during active launch
  useEffect(() => {
    if (!launchedProjectID || step !== "launching") return;

    const unsubs = [
      EventsOn("process-started", (d: { projectID?: string }) => {
        if (d?.projectID === launchedProjectID) reconcile(launchedProjectID);
      }),
      EventsOn("server-health", (d: { projectID?: string }) => {
        if (d?.projectID === launchedProjectID) reconcile(launchedProjectID);
      }),
      EventsOn("tunnel-status", (d: { projectID?: string; status: string; error?: string }) => {
        if (d?.projectID === launchedProjectID) {
          reconcile(launchedProjectID);
          if (d.status === "FAILED") {
            setIsFailed(true);
            setFailedReason(d.error || "Tunnel connection failed");
          }
        }
      }),
      EventsOn("process-exit", (d: { projectID?: string; code: number; reason?: string }) => {
        if (d?.projectID === launchedProjectID) {
          reconcile(launchedProjectID);
          if (d.code !== 0) {
            setIsFailed(true);
            setFailedReason(d.reason || `Server process exited with code ${d.code}`);
          }
        }
      }),
    ];

    // Low frequency bounded reconciliation (every 1.5s, max 45s)
    reconcile(launchedProjectID);
    const interval = window.setInterval(() => {
      reconcile(launchedProjectID);
    }, 1500);
    reconcileTimerRef.current = interval;

    // Launch timeout guard
    launchTimeoutRef.current = window.setTimeout(() => {
      if (!isFailed) {
        setIsFailed(true);
        setFailedReason("Launch timed out waiting for server response");
      }
      if (reconcileTimerRef.current) clearInterval(reconcileTimerRef.current);
    }, (runConfig?.healthStartup || 45) * 1000);

    return () => {
      unsubs.forEach((unsub) => unsub());
      cleanupTimers();
    };
  }, [launchedProjectID, step, reconcile, cleanupTimers, isFailed]);

  // Compute step statuses from real projectState snapshot
  const isPublishingEnabled = Boolean(
    runConfig &&
      (projectState?.config?.publishing?.mode === "temporary" ||
        projectState?.config?.publishing?.mode === "named" ||
        (!projectState?.config && runConfig.port > 0)),
  );

  const steps: LaunchStepStates = {
    validate: "done",
    process: "running",
    health: "pending",
    publishing: isPublishingEnabled ? "pending" : "skipped",
  };

  const procStatus = projectState?.processStatus || projectState?.status || "starting";
  const hlthStatus = projectState?.healthStatus || "unknown";
  const pubStatus = projectState?.publishingStatus || projectState?.tunnelStatus || "CONNECTING";

  if (procStatus === "running") {
    steps.process = "done";
  } else if (procStatus === "failed" || projectState?.status === "error") {
    steps.process = "failed";
  }

  if (steps.process === "done") {
    if (hlthStatus === "healthy") {
      steps.health = "done";
    } else if (hlthStatus === "unhealthy") {
      steps.health = "failed";
    } else {
      steps.health = "running";
    }
  }

  if (isPublishingEnabled && steps.health === "done") {
    if (pubStatus === "connected" || pubStatus === "CONNECTED") {
      steps.publishing = "done";
    } else if (pubStatus === "failed" || pubStatus === "FAILED") {
      steps.publishing = "failed";
    } else {
      steps.publishing = "running";
    }
  }

  const isLaunchDone =
    steps.validate === "done" &&
    steps.process === "done" &&
    steps.health === "done" &&
    (!isPublishingEnabled || steps.publishing === "done");

  const canRunLocally = steps.process === "done" && steps.health === "done" && steps.publishing === "failed";

  // Auto-close on complete
  useEffect(() => {
    if (isLaunchDone && !isFailed) {
      cleanupTimers();
      doneTimerRef.current = window.setTimeout(() => {
        onClose();
      }, 1200);
    }
  }, [isLaunchDone, isFailed, onClose, cleanupTimers]);

  const launchOperation = useRef(0);
  const handleGoLive = (config: RunConfig) => {
    if (!scanResult) return;
    setRunConfig(config);
    setStep("launching");
    setIsFailed(false);
    setFailedReason("");

    const operation = ++launchOperation.current;
    onComplete(scanResult, config).then((id) => {
		if (operation !== launchOperation.current) {if (id) void StopProject(id);return;}
		if (!id) {
			setIsFailed(true);
			setFailedReason(t.startFailToast);
			return;
		}
		setLaunchedProjectID(id);
	}).catch((err) => {
		if (operation !== launchOperation.current) return;
		setIsFailed(true);
		setFailedReason(err?.message || String(err));
	});
  };

  // Real cancel stops the run and leaves the project registered as stopped
  const handleCancelLaunch = async () => {
    ++launchOperation.current;
    cleanupTimers();
    if (launchedProjectID) {
      try {
        await StopProject(launchedProjectID);
      } catch {
        // Ignore stop error on exit
      }
    }
    onClose();
  };

  const handleRetry = async () => {
    if (!launchedProjectID) {
      // Registration/validation failed before a project ID existed. A retry
      // must return to the editable form instead of silently doing nothing.
      handleEditSettings();
      return;
    }
    setIsFailed(false);
    setFailedReason("");
    try {
      const current = await GetProject(launchedProjectID);
      if (current.processStatus === "running" || current.status === "running") await RetryPublishing(launchedProjectID);
      else await StartProject(launchedProjectID);
      reconcile(launchedProjectID);
    } catch (err) {
      setIsFailed(true);
      setFailedReason(String(err));
    }
  };

  const handleRunLocally = () => {
    cleanupTimers();
    onClose();
  };

  const handleEditSettings = () => {
    cleanupTimers();
    setStep("control");
  };

  const handleViewLogs = () => {
    cleanupTimers();
    if (launchedProjectID && onViewProject) {
      onViewProject(launchedProjectID);
    }
    onClose();
  };

  const close = step === "launching" && !isLaunchDone ? handleCancelLaunch : onClose;
  const dialog = useRef<HTMLDivElement>(null);
  useEffect(() => { dialog.current?.scrollTo?.(0, 0); }, [step]);

  return (
    <MotionConfig reducedMotion="user">
    <AnimatePresence>
      {open && (
        <motion.div
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-3 sm:p-6"
        >
          <motion.div
            ref={dialog}
            initial={{ opacity: 0, y: 12 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            exit={{ opacity: 0, y: 8 }}
            transition={{ duration: 0.2, ease: "easeOut" }}
            className="max-h-[92vh] w-full max-w-3xl overflow-y-auto rounded-2xl border border-line bg-surface text-sm text-fg shadow-xl"
            aria-label={t.addProject}
            role="dialog"
            aria-modal="true"
          >
            <DialogFocus dialog={dialog} close={close} />
            <header className="sticky top-0 z-10 flex items-center justify-between gap-2 border-b border-line bg-surface px-4 py-3 sm:px-6">
              <ol className="flex items-center gap-2 sm:gap-3">
                {stepOrder.map((item, i) => {
                  const done = i < stepOrder.indexOf(step);
                  return (
                    <li key={item} aria-current={step === item ? "step" : undefined}
                      className={`flex items-center gap-2 text-[13px] font-medium ${step === item ? "text-fg" : "text-muted"}`}>
                      {i > 0 && <span className={`h-px w-4 sm:w-8 ${done || step === item ? "bg-accent" : "bg-line"}`} />}
                      <span aria-hidden className={`grid size-6 place-items-center rounded-full text-xs font-semibold transition-colors ${step === item ? "bg-accent text-on-accent" : done ? "bg-accent/10 text-accent" : "bg-raised border border-line"}`}>
                        {done ? <Check size={14} /> : i + 1}
                      </span>
                      <span className={step === item ? "" : "sr-only sm:not-sr-only"}>{labels[i]}</span>
                    </li>
                  );
                })}
              </ol>
              <button onClick={close} aria-label={step === "launching" && !isLaunchDone ? t.cancel : t.close}
                className="grid size-10 shrink-0 cursor-pointer place-items-center rounded-lg text-muted transition-colors hover:bg-raised hover:text-fg">
                <X size={18} aria-hidden />
              </button>
            </header>
            <div className="p-4 sm:p-6">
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
                    <ControlPanel scan={scanResult} onGoLive={handleGoLive} initialConfig={runConfig || undefined} />
                  </motion.div>
                )}

                {step === "launching" && (
                  <motion.div
                    key="launching"
                    initial={{ opacity: 0, x: 20 }}
                    animate={{ opacity: 1, x: 0 }}
                    exit={{ opacity: 0, x: -20 }}
                    transition={{ duration: 0.15 }}
                  >
                    <Launching
                      steps={steps}
                      isPublishingEnabled={isPublishingEnabled}
                      failedReason={failedReason}
                      isFailed={isFailed}
                      canRunLocally={canRunLocally}
                      onCancel={close}
                      onRetry={handleRetry}
                      onRunLocally={handleRunLocally}
                      onEditSettings={handleEditSettings}
                      onViewLogs={handleViewLogs}
                    />
                  </motion.div>
                )}
              </AnimatePresence>
            </div>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>
    </MotionConfig>
  );
};

// The modal stays mounted between openings, so focus belongs to its visible subtree.
function DialogFocus({ dialog, close }: { dialog: React.RefObject<HTMLDivElement | null>; close: () => void }) {
  useDialogFocus(dialog, close);
  return null;
}

export default AddProjectModal;
