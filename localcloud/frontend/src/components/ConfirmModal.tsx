import { useRef } from "react";
import { useDialogFocus } from "../lib/useDialogFocus";
import { createPortal } from "react-dom";
import { motion, AnimatePresence } from "framer-motion";
import { TriangleAlert } from "lucide-react";
import { useT } from "../i18n";

interface ConfirmModalProps {
  open: boolean;
  title: string;
  body: string;
  confirmLabel?: string;
details?: Readonly<{ label: string; value: string }>;
onConfirm: () => void;
  onClose: () => void;
}

export function ConfirmModal({ open, ...props }: ConfirmModalProps) {
  return createPortal(
    <AnimatePresence>{open && <Confirmation {...props} />}</AnimatePresence>,
    document.body
  );
}

function Confirmation({ title, body, confirmLabel, details, onConfirm, onClose }: Omit<ConfirmModalProps, "open">) {
  const t = useT();
  const dialog = useRef<HTMLDivElement>(null);
  useDialogFocus(dialog, onClose);

  return (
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
        className="flex max-h-[calc(100dvh-2rem)] w-full max-w-sm flex-col overflow-hidden rounded-2xl border border-line bg-surface p-5"
        onClick={(e) => e.stopPropagation()}
        ref={dialog}
        role="alertdialog"
        aria-modal="true"
        aria-label={title}
      >
        <div className="flex shrink-0 items-start gap-3">
          <div className="shrink-0 rounded-lg border border-warn/20 bg-warn/10 p-2">
            <TriangleAlert className="h-4 w-4 text-warn-fg" aria-hidden />
          </div>
          <div className="min-w-0">
            <h3 className="text-base font-semibold [overflow-wrap:anywhere] tracking-tight text-fg">{title}</h3>
          </div>
        </div>
        <div className="max-h-[45dvh] overflow-y-auto">
          <p className="mt-1 whitespace-pre-line text-sm leading-relaxed text-muted [overflow-wrap:anywhere]">{body}</p>
          {details && (
            <textarea
              aria-label={details.label}
              readOnly
              rows={Math.min(9, Math.max(1, details.value.split('\n').length))}
              value={details.value}
              className="mt-3 max-h-[13.5rem] w-full resize-none overflow-y-auto rounded-lg border border-line bg-surface px-3 py-2 font-mono text-xs leading-6 text-fg [overflow-wrap:anywhere]"
            />
          )}
        </div>
        <div className="mt-5 flex shrink-0 flex-wrap justify-end gap-2">
          <button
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
  );
}

export default ConfirmModal;
