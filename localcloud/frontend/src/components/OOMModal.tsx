import { motion, AnimatePresence } from "framer-motion";
import { AlertTriangle, RotateCcw, Settings } from "lucide-react";
import { useT } from "../i18n";

interface OOMModalProps {
  open: boolean;
  memoryLimit: number;
  onRestart: () => void;
  onChangeSettings: () => void;
}

export function OOMModal({ open, memoryLimit, onRestart, onChangeSettings }: OOMModalProps) {
  const t = useT();
  return (
    <AnimatePresence>
      {open && (
        <motion.div
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          transition={{ duration: 0.2 }}
          className="fixed inset-0 z-[60] flex items-center justify-center bg-bg/80 p-4"
        >
          <motion.div
            initial={{ opacity: 0, scale: 0.95, y: 10 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            exit={{ opacity: 0, scale: 0.95, y: 10 }}
            transition={{ duration: 0.2, ease: "easeOut" }}
            role="alertdialog" aria-modal="true" aria-label={t.oomTitle}
            className="w-full max-h-[90dvh] overflow-y-auto max-w-md bg-surface border border-line rounded-xl p-6"
          >
            <div className="flex items-start gap-4">
              <div className="w-10 h-10 rounded-xl bg-bad/10 border border-bad/20 flex items-center justify-center shrink-0">
                <AlertTriangle className="w-5 h-5 text-bad-fg" />
              </div>
              <div className="flex-1 min-w-0">
                <h2 className="text-base font-bold text-fg tracking-tight">
                  {t.oomTitle}
                </h2>
                <p className="text-sm text-muted mt-2 leading-relaxed">
                  {t.oomBody}
                </p>
                <div className="mt-3 bg-bg border border-line rounded-lg px-3 py-2 font-mono text-xs text-muted">
                  {t.oomLimitLabel}:{" "}
                  <span className="text-bad-fg font-bold">{memoryLimit} MB</span>
                </div>
                <p className="text-xs text-faint mt-3 leading-relaxed">
                  {t.oomHint}
                </p>
              </div>
            </div>

            <div className="flex flex-wrap gap-3 mt-6">
              <button
                onClick={onRestart}
                className="flex-1 flex items-center justify-center gap-2 py-2.5 bg-accent hover:bg-accent-strong active:scale-[0.98] rounded-lg text-sm font-semibold text-on-accent transition-all cursor-pointer"
              >
                <RotateCcw className="w-3.5 h-3.5" aria-hidden />
                {t.restart}
              </button>
              <button
                onClick={onChangeSettings}
                className="flex-1 flex items-center justify-center gap-2 py-2.5 bg-surface hover:bg-line/40 border border-line rounded-lg text-sm font-semibold text-muted transition-all cursor-pointer"
              >
                <Settings className="w-3.5 h-3.5" aria-hidden />
                {t.changeSettings}
              </button>
            </div>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>
  );
}

export default OOMModal;
