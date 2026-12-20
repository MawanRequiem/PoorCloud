import React, { useState, useEffect, useRef, useCallback } from "react";
import { motion, AnimatePresence } from "framer-motion";
import { X } from "lucide-react";
import { DropZone } from "../screens/DropZone";
import { ControlPanel } from "../screens/ControlPanel";
import { Launching, type LaunchStepStates } from "../screens/Launching";
import type { ScanResult, RunConfig, ProjectState } from "../types";
import { StartProject, StopProject, GetProject, RetryPublishing } from "../../wailsjs/go/main/App";
import { EventsOn } from "../../wailsjs/runtime/runtime";
import { useT } from "../i18n";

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

  return (
    <AnimatePresence>
      {open && (
        <motion.div
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          className="fixed inset-0 z-50 flex items-center justify-center bg-bg/80 p-4"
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
            <div className="relative rounded-xl border border-line bg-surface p-6">
              <button
                onClick={step === "launching" ? handleCancelLaunch : onClose}
                aria-label={t.close}
                className="absolute right-4 top-4 z-10 cursor-pointer rounded-lg p-1.5 text-muted transition-all hover:bg-line/40 hover:text-fg"
              >
                <X className="h-4 w-4" aria-hidden />
              </button>

              {/* Step indicator */}
              <div className="mb-6 flex items-center justify-center gap-2">
                {["dropzone", "control", "launching"].map((s, i) => (
                  <div key={s} className="flex items-center gap-2">
                    <div
                      className={`flex h-5 w-5 items-center justify-center rounded-full font-mono text-[9px] font-bold transition-all ${
                        step === s
                          ? "bg-accent text-white"
                          : stepOrder.indexOf(step) > stepOrder.indexOf(s as Step)
                            ? "bg-ok text-white"
                            : "bg-line text-faint"
                      }`}
                      aria-current={step === s ? "step" : undefined}
                    >
                      {step > s || (step === "launching" && s === "dropzone") ? "✓" : i + 1}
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
                      onCancel={handleCancelLaunch}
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
  );
};

export default AddProjectModal;
