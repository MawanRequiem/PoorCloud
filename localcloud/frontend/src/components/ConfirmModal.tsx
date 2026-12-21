import { useEffect } from "react";
import { createPortal } from "react-dom";
import { motion, AnimatePresence } from "framer-motion";
import { TriangleAlert } from "lucide-react";
import { useT } from "../i18n";

interface ConfirmModalProps {
  open: boolean;
  title: string;
  body: string;
  confirmLabel?: string;
  onConfirm: () => void;
  onClose: () => void;
}

export function ConfirmModal({ open, title, body, confirmLabel, onConfirm, onClose }: ConfirmModalProps) {
  const t = useT();

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  // Portal keeps the dialog above every stacking context in the app.
  return createPortal(
    <AnimatePresence>
      {open && (
        <motion.div
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          transition={{ duration: 0.15 }}
          className="fixed inset-0 z-[70] flex items-center justify-center bg-black/60 p-4"
          onClick={onClose}
        >
          <motion.div
            initial={{ opacity: 0, scale: 0.96 }}
            animate={{ opacity: 1, scale: 1 }}
            exit={{ opacity: 0, scale: 0.96 }}
            transition={{ duration: 0.15 }}
            className="w-full max-w-sm rounded-2xl border border-line bg-surface p-5"
            onClick={(e) => e.stopPropagation()}
            role="alertdialog"
            aria-modal="true"
            aria-label={title}
          >
            <div className="flex items-start gap-3">
              <div className="shrink-0 rounded-lg border border-warn/20 bg-warn/10 p-2">
                <TriangleAlert className="h-4 w-4 text-warn-fg" aria-hidden />
              </div>
              <div className="min-w-0">
                <h3 className="text-base font-semibold [overflow-wrap:anywhere] tracking-tight text-fg">{title}</h3>
                <p className="mt-1 text-sm leading-relaxed text-muted">{body}</p>
              </div>
            </div>
            <div className="mt-5 flex justify-end gap-2">
              <button
                autoFocus
                onClick={onClose}
                aria-label={t.cancel}
                className="cursor-pointer rounded-lg border border-line px-3 py-2 text-sm font-semibold text-muted transition-all hover:border-line-strong hover:text-fg"
              >
                {t.cancel}
              </button>
              <button
                onClick={onConfirm}
                aria-label={confirmLabel ?? t.stopAction}
                className="cursor-pointer rounded-lg border border-bad/20 bg-bad/10 px-4 py-2 text-sm font-bold text-bad-fg transition-all hover:bg-bad/20"
              >
                {confirmLabel ?? t.stopAction}
              </button>
            </div>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>,
    document.body
  );
}

export default ConfirmModal;
