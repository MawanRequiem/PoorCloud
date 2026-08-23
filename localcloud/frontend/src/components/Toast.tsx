import { useSyncExternalStore } from "react";
import { X, CheckCircle2, AlertCircle, Info } from "lucide-react";
import { subscribeToasts, getToasts, dismissToast, type Toast } from "../lib/toast";

// External store hook: toasts live outside React so any module can push one.
function useToasts(): Toast[] {
  return useSyncExternalStore(subscribeToasts, getToasts, getToasts);
}

const ICONS = {
  success: CheckCircle2,
  error: AlertCircle,
  info: Info,
} as const;

const ACCENT = {
  success: "text-ok-fg",
  error: "text-bad-fg",
  info: "text-accent",
} as const;

export function Toasts() {
  const toasts = useToasts();

  return (
    <div
      aria-live="polite"
      className="fixed bottom-4 right-4 z-[90] flex w-80 flex-col gap-2"
    >
      {toasts.map((toast) => {
        const Icon = ICONS[toast.kind];
        return (
          <div
            key={toast.id}
            role={toast.kind === "error" ? "alert" : "status"}
            className="pointer-events-auto flex items-start gap-2.5 rounded-xl border border-line bg-surface p-3 shadow-lg"
          >
            <Icon className={`mt-0.5 h-4 w-4 shrink-0 ${ACCENT[toast.kind]}`} aria-hidden />
            <div className="min-w-0 flex-1">
              <p className="text-xs font-semibold text-fg">{toast.message}</p>
              {toast.detail && (
                <p className="mt-0.5 break-words text-[10px] leading-relaxed text-muted">
                  {toast.detail}
                </p>
              )}
              {toast.action && (
                <button
                  onClick={() => {
                    toast.action!.run();
                    dismissToast(toast.id);
                  }}
                  className="mt-1.5 cursor-pointer rounded-md border border-accent/40 bg-accent/10 px-2 py-1 font-mono text-[10px] font-bold text-accent transition-colors hover:bg-accent/20"
                >
                  {toast.action.label}
                </button>
              )}
            </div>
            <button
              onClick={() => dismissToast(toast.id)}
              aria-label="Dismiss notification"
              className="shrink-0 cursor-pointer rounded p-0.5 text-faint transition-colors hover:text-fg"
            >
              <X className="h-3.5 w-3.5" aria-hidden />
            </button>
          </div>
        );
      })}
    </div>
  );
}

export default Toasts;
