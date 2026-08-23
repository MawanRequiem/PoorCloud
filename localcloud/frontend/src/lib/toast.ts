export type ToastKind = "success" | "error" | "info";

export interface ToastAction {
  label: string;
  run: () => void;
}

export interface Toast {
  id: number;
  kind: ToastKind;
  message: string;
  detail?: string;
  action?: ToastAction;
}

let toasts: Toast[] = [];
let nextId = 1;
const listeners = new Set<(t: Toast[]) => void>();

function emit() {
  const snapshot = [...toasts];
  listeners.forEach((l) => l(snapshot));
}

export function subscribeToasts(listener: (t: Toast[]) => void): () => void {
  listeners.add(listener);
  listener([...toasts]);
  return () => {
    listeners.delete(listener);
  };
}

export function pushToast(
  kind: ToastKind,
  message: string,
  opts?: { detail?: string; action?: ToastAction; ttlMs?: number },
): number {
  const toast: Toast = {
    id: nextId++,
    kind,
    message,
    detail: opts?.detail,
    action: opts?.action,
  };
  // Keep the newest three; older ones drop off.
  toasts = [...toasts.slice(-2), toast];
  emit();
  const ttl = opts?.ttlMs ?? (kind === "error" ? 8000 : 4500);
  if (ttl > 0) setTimeout(() => dismissToast(toast.id), ttl);
  return toast.id;
}

export function dismissToast(id: number) {
  if (!toasts.some((t) => t.id === id)) return;
  toasts = toasts.filter((t) => t.id !== id);
  emit();
}

/** Snapshot getter for useSyncExternalStore. */
export function getToasts(): Toast[] {
  return toasts;
}
