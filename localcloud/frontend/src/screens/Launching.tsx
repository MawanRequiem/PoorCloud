import React from "react";
import { Settings, CheckCircle, AlertTriangle, Play, FileText, ArrowLeft, RefreshCw, X } from "lucide-react";
import { useT } from "../i18n";

export type StepStatus = "pending" | "running" | "done" | "failed" | "skipped";

export interface LaunchStepStates {
  validate: StepStatus;
  process: StepStatus;
  health: StepStatus;
  publishing: StepStatus;
}

interface LaunchingProps {
  steps: LaunchStepStates;
  isPublishingEnabled: boolean;
  failedReason?: string;
  isFailed: boolean;
  canRunLocally?: boolean;
  onCancel: () => void;
  onRetry: () => void;
  onRunLocally?: () => void;
  onEditSettings?: () => void;
  onViewLogs?: () => void;
}

export const Launching: React.FC<LaunchingProps> = ({
  steps,
  isPublishingEnabled,
  failedReason,
  isFailed,
  canRunLocally,
  onCancel,
  onRetry,
  onRunLocally,
  onEditSettings,
  onViewLogs,
}) => {
  const t = useT();

  const StepRow = ({
    status,
    labelRunning,
    labelDone,
  }: {
    status: StepStatus;
    labelRunning: string;
    labelDone: string;
  }) => {
    let dotClass = "bg-gray-700";
    let textClass = "text-faint";
    let suffix = "";

    if (status === "done") {
      dotClass = "bg-ok";
      textClass = "text-fg";
      suffix = " ✓";
    } else if (status === "running") {
      dotClass = "bg-accent animate-pulse";
      textClass = "text-fg font-medium";
    } else if (status === "failed") {
      dotClass = "bg-bad";
      textClass = "text-bad-fg font-semibold";
      suffix = " ✗";
    } else if (status === "skipped") {
      textClass = "text-faint italic";
      suffix = " (off)";
    }

    return (
      <div className="flex items-center justify-between py-1">
        <div className="flex items-center gap-3">
          <span className={`h-2 w-2 rounded-full shrink-0 ${dotClass}`} aria-hidden />
          <span className={textClass}>
            {status === "done" ? labelDone : labelRunning}
            {suffix}
          </span>
        </div>
        {status === "running" && (
          <span className="h-3 w-3 border-2 border-accent border-t-transparent rounded-full animate-spin shrink-0" />
        )}
      </div>
    );
  };

  const anyRunning =
    steps.validate === "running" ||
    steps.process === "running" ||
    steps.health === "running" ||
    steps.publishing === "running";

  const allDone =
    steps.validate === "done" &&
    steps.process === "done" &&
    steps.health === "done" &&
    (!isPublishingEnabled || steps.publishing === "done");

  return (
    <div className="mx-auto flex w-full max-w-md flex-col py-2">
      <div className="mb-5 flex items-center justify-between">
        <h2 className="flex items-center gap-2 text-base font-bold tracking-tight text-fg">
          <Settings
            className={`h-4 w-4 text-accent ${anyRunning ? "animate-spin" : ""}`}
            aria-hidden
          />
          {t.goLive}
        </h2>
        {/* Real cancellation is always available during active stages */}
        {anyRunning && (
          <button
            onClick={onCancel}
            className="flex items-center gap-1.5 px-2.5 py-1 text-xs font-mono font-medium text-muted hover:text-bad-fg border border-line rounded-lg hover:border-bad/30 transition-all cursor-pointer"
            aria-label={t.cancel}
          >
            <X className="h-3 w-3" />
            {t.cancel}
          </button>
        )}
      </div>

      <div className="space-y-2 rounded-xl border border-line/60 bg-surface/40 p-4 font-mono text-xs">
        <StepRow
          status={steps.validate}
          labelRunning={t.stepValidate}
          labelDone={t.stepValidateDone}
        />
        <StepRow
          status={steps.process}
          labelRunning={t.stepServer}
          labelDone={t.stepServerDone}
        />
        <StepRow
          status={steps.health}
          labelRunning={t.stepResponse}
          labelDone={t.stepResponseDone}
        />
        {isPublishingEnabled && (
          <StepRow
            status={steps.publishing}
            labelRunning={t.stepTunnel}
            labelDone={t.stepTunnelDone}
          />
        )}
      </div>

      {isFailed && (
        <div className="mt-5 rounded-xl border border-bad/30 bg-bad/10 p-4 font-mono text-xs text-bad-fg">
          <div className="flex items-start gap-2 mb-2">
            <AlertTriangle className="h-4 w-4 text-bad shrink-0 mt-0.5" />
            <div>
              <p className="font-bold">{t.launchFailedTitle}</p>
              {failedReason && <p className="mt-1 text-muted break-words">{failedReason}</p>}
            </div>
          </div>

          <div className="mt-4 flex flex-wrap gap-2 pt-2 border-t border-bad/20">
            {canRunLocally && onRunLocally && (
              <button
                onClick={onRunLocally}
                className="flex items-center gap-1.5 rounded-lg border border-ok/30 bg-ok/15 px-3 py-1.5 text-xs font-semibold text-ok-fg transition-all hover:bg-ok/25 cursor-pointer"
              >
                <Play className="h-3 w-3 fill-current" />
                {t.runLocally}
              </button>
            )}
            <button
              onClick={onRetry}
              className="flex items-center gap-1.5 rounded-lg border border-accent/40 bg-accent/15 px-3 py-1.5 text-xs font-semibold text-accent transition-all hover:bg-accent/30 cursor-pointer"
            >
              <RefreshCw className="h-3 w-3" />
              {t.retry}
            </button>
            {onEditSettings && (
              <button
                onClick={onEditSettings}
                className="flex items-center gap-1.5 rounded-lg border border-line bg-surface px-3 py-1.5 text-xs font-medium text-muted transition-all hover:border-line-strong hover:text-fg cursor-pointer"
              >
                <ArrowLeft className="h-3 w-3" />
                {t.backToSettings}
              </button>
            )}
            {onViewLogs && (
              <button
                onClick={onViewLogs}
                className="flex items-center gap-1.5 rounded-lg border border-line bg-surface px-3 py-1.5 text-xs font-medium text-muted transition-all hover:border-line-strong hover:text-fg cursor-pointer"
              >
                <FileText className="h-3 w-3" />
                {t.viewLogs}
              </button>
            )}
            <button
              onClick={onCancel}
              className="flex items-center gap-1.5 rounded-lg border border-line px-3 py-1.5 text-xs font-medium text-muted transition-all hover:text-bad-fg cursor-pointer ml-auto"
            >
              {t.cancel}
            </button>
          </div>
        </div>
      )}

      {allDone && (
        <div className="mt-5 flex items-center justify-between rounded-xl border border-ok/30 bg-ok/10 p-3 text-xs font-mono text-ok-fg">
          <div className="flex items-center gap-2">
            <CheckCircle className="h-4 w-4" />
            <span>{t.stepServerDone}</span>
          </div>
          <button
            onClick={onCancel}
            className="cursor-pointer rounded-lg border border-ok/30 bg-ok/20 px-3 py-1 text-xs font-semibold text-ok-fg hover:bg-ok/30 transition-all"
          >
            {t.close}
          </button>
        </div>
      )}
    </div>
  );
};

export default Launching;
