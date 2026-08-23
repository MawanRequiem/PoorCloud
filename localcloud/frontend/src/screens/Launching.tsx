import React from "react";
import { Settings } from "lucide-react";
import { useT } from "../i18n";

export interface LaunchView {
  serverStarting: boolean;
  serverReady: boolean;
  tunnelConnecting: boolean;
  tunnelReady: boolean;
}

interface LaunchingProps {
  view: LaunchView;
  failedReason: string;
  onRetry: () => void;
  onCancel: () => void;
}

export const Launching: React.FC<LaunchingProps> = ({
  view,
  failedReason,
  onRetry,
  onCancel,
}) => {
  const t = useT();

  const Step = ({
    active,
    done,
    labelRunning,
    labelDone,
  }: {
    active: boolean;
    done: boolean;
    labelRunning: string;
    labelDone: string;
  }) => (
    <div className="flex items-center gap-3">
      <span
        className={`h-2 w-2 rounded-full ${
          done
            ? "bg-emerald-400"
            : active
              ? "bg-indigo-400 animate-pulse"
              : "bg-gray-700"
        }`}
        aria-hidden
      />
      <span
        className={
          done ? "text-white" : active ? "text-white" : "text-faint"
        }
      >
        {done ? labelDone : labelRunning}
        {done && " ✓"}
      </span>
    </div>
  );

  const anyActive = view.serverStarting || view.tunnelConnecting;

  return (
    <div className="mx-auto flex w-full max-w-md flex-col py-4">
      <h2 className="mb-5 flex items-center gap-2 text-base font-bold tracking-tight text-white">
        <Settings
          className={`h-4 w-4 text-accent ${anyActive ? "animate-spin" : ""}`}
          aria-hidden
        />
        {t.goLive}
      </h2>

      <div className="space-y-3.5 rounded-xl border border-line/60 bg-surface/40 p-4 font-mono text-xs">
        <Step
          active={view.serverStarting}
          done={view.serverReady}
          labelRunning={t.stepServer}
          labelDone={t.stepServerDone}
        />
        <Step
          active={view.tunnelConnecting}
          done={view.tunnelReady}
          labelRunning={t.stepTunnel}
          labelDone={t.stepTunnelDone}
        />
      </div>

      {failedReason ? (
        <div className="mt-5 rounded-xl border border-rose-900/40 bg-rose-950/20 p-4 font-mono text-xs text-bad-fg">
          <p className="mb-1 font-bold">{t.launchFailedTitle}</p>
          <p className="break-words">{failedReason}</p>
          <div className="mt-3 flex gap-2">
            <button
              onClick={onRetry}
              className="cursor-pointer rounded border border-accent/40 bg-accent/15 px-3 py-1.5 text-[10px] font-semibold text-accent transition-all hover:bg-accent/40"
            >
              {t.retry}
            </button>
            <button
              onClick={onCancel}
              className="cursor-pointer rounded border border-rose-800/40 bg-rose-900/40 px-3 py-1.5 text-[10px] font-semibold text-bad-fg transition-all hover:bg-rose-800/40"
            >
              {t.backToSettings}
            </button>
          </div>
        </div>
      ) : (
        !anyActive && (
          <div className="mt-6 flex justify-end">
            <button
              onClick={onCancel}
              className="cursor-pointer rounded-xl border border-line bg-bg px-4 py-2 text-xs font-semibold text-muted transition-all hover:border-line-strong hover:bg-surface hover:text-white"
            >
              {t.close}
            </button>
          </div>
        )
      )}
    </div>
  );
};

export default Launching;
