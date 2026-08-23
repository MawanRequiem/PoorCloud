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
  success: "text-emerald-400",
  error: "text-rose-400",
  info: "text-indigo-400",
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
            className="pointer-events-auto flex items-start gap-2.5 rounded-xl border border-[#1f2937] bg-[#111827] p-3 shadow-lg"
          >
            <Icon className={`mt-0.5 h-4 w-4 shrink-0 ${ACCENT[toast.kind]}`} aria-hidden />
            <div className="min-w-0 flex-1">
              <p className="text-xs font-semibold text-[#f3f4f6]">{toast.message}</p>
              {toast.detail && (
                <p className="mt-0.5 break-words text-[10px] leading-relaxed text-[#9ca3af]">
                  {toast.detail}
                </p>
              )}
              {toast.action && (
                <button
                  onClick={() => {
                    toast.action!.run();
                    dismissToast(toast.id);
                  }}
                  className="mt-1.5 cursor-pointer rounded-md border border-[#6366f1]/40 bg-[#6366f1]/10 px-2 py-1 font-mono text-[10px] font-bold text-indigo-300 transition-colors hover:bg-[#6366f1]/20"
                >
                  {toast.action.label}
                </button>
              )}
            </div>
            <button
              onClick={() => dismissToast(toast.id)}
              aria-label="Dismiss notification"
              className="shrink-0 cursor-pointer rounded p-0.5 text-[#6b7280] transition-colors hover:text-[#f3f4f6]"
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
