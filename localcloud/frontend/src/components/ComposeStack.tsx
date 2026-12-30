import { useState } from 'react';
import type { projects } from '../../wailsjs/go/models';
import { useLang } from '../i18n';
import { ConfirmModal } from './ConfirmModal';
type StackAction = 'start' | 'stop';
const copy = {
  en: {
    region: 'Compose stack',
    start: 'Start stack',
    stop: 'Stop stack',
    startTitle: 'Start Compose stack?',
    stopTitle: 'Stop Compose stack?',
    safety: 'Only freshly verified PoorCloud-owned containers can be changed. Shared or external containers are never changed.',
    linked: (count: number) => `Unavailable while linked to ${count} ${count === 1 ? 'project' : 'projects'}.`,
    missingStatus: 'Status unavailable',
    pending: 'Working…',
  },
  id: {
    region: 'Stack Compose',
    start: 'Jalankan stack',
    stop: 'Hentikan stack',
    startTitle: 'Jalankan stack Compose?',
    stopTitle: 'Hentikan stack Compose?',
    safety: 'Hanya container milik PoorCloud yang baru diverifikasi yang dapat diubah. Container bersama atau eksternal tidak akan pernah diubah.',
    linked: (count: number) => `Tidak tersedia saat tertaut ke ${count} proyek.`,
    missingStatus: 'Status tidak tersedia',
    pending: 'Sedang diproses…',
  },
};
type Props = Readonly<{
  stack: projects.DockerObject;
  busy?: boolean;
  onAction: (stack: projects.DockerObject, action: StackAction) => Promise<void>;
}>;
export function ComposeStack({ stack, busy = false, onAction }: Props) {
  const { lang } = useLang();
  const text = copy[lang];
  const [pending, setPending] = useState<StackAction>();
  const [error, setError] = useState('');
  const [acting, setActing] = useState(false);
  const running = /running|up/i.test(stack.status);
  const available = stack.kind === 'compose' && stack.owned && stack.linkedProjects === 0 && !!stack.daemon && !!stack.id;
  const action = async () => {
    if (!pending || acting || busy || !available) return;
    const selected = pending;
    setError('');
    setActing(true);
    try {
      await onAction(stack, selected);
      setPending(undefined);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      setActing(false);
    }
  };
  const actionLabel = running ? text.stop : text.start;
  const dialogTitle = pending === 'stop' ? text.stopTitle : text.startTitle;
  const body = `${stack.name} (${stack.daemon}). ${text.safety}`;
  return (
    <section aria-label={`${text.region} ${stack.name}`} className="rounded-xl border border-line bg-panel p-4">
      <div className="flex items-center justify-between gap-4">
        <div className="min-w-0">
          <h3 className="truncate font-semibold text-fg">{stack.name}</h3>
          <p className="break-all text-xs text-muted">{stack.status || text.missingStatus} · {stack.daemon}</p>
        </div>
        <button type="button" disabled={busy || acting || !available} onClick={() => setPending(running ? 'stop' : 'start')} className="focus-ring rounded-lg border border-line px-3 py-2 text-fg disabled:opacity-50">
          {actionLabel}
        </button>
      </div>
      {stack.linkedProjects > 0 && <p className="mt-2 text-xs text-muted">{text.linked(stack.linkedProjects)}</p>}
      {error && <p role="alert" className="mt-3 text-xs text-danger">{error}</p>}
      {pending && <ConfirmModal
        open={!!pending}
        title={dialogTitle}
        body={body}
        confirmLabel={acting ? text.pending : text[pending]}
        onConfirm={action}
        onClose={() => { if (!acting) setPending(undefined); }}
      />}
    </section>
  );
}
