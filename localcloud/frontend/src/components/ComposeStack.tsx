import { useState } from 'react';
import type { projects } from '../../wailsjs/go/models';
import { ConfirmModal } from './ConfirmModal';

type StackAction = 'start' | 'stop';

export function ComposeStack({stack, busy = false, onAction}: {stack: projects.DockerObject; busy?: boolean; onAction: (stack: projects.DockerObject, action: StackAction) => Promise<void>}) {
  const [pending, setPending] = useState<StackAction>();
  const [error, setError] = useState('');
  const [acting, setActing] = useState(false);
  const action = async () => {
    if (!pending || acting) return;
    const selected = pending;
    setError('');
    setActing(true);
    try { await onAction(stack, selected); setPending(undefined); }
    catch (reason) { setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { setActing(false); }
  };
  const running = /running|up/i.test(stack.status);
  const available = stack.kind === 'compose' && stack.owned && stack.linkedProjects === 0 && !!stack.daemon && !!stack.id;
  return <section aria-label={`Compose stack ${stack.name}`} className="rounded-xl border border-line bg-panel p-4">
    <div className="flex items-center justify-between gap-4">
      <div className="min-w-0"><h3 className="truncate font-semibold text-fg">{stack.name}</h3><p className="text-xs text-muted">{stack.status || 'Status unavailable'} · {stack.daemon}</p></div>
      <button type="button" disabled={busy || acting || !available} onClick={() => setPending(running ? 'stop' : 'start')} className="focus-ring rounded-lg border border-line px-3 py-2 text-fg disabled:opacity-50">
        {running ? 'Stop stack' : 'Start stack'}
      </button>
    </div>
    {stack.linkedProjects > 0 && <p className="mt-2 text-xs text-muted">Unavailable while linked to {stack.linkedProjects} {stack.linkedProjects === 1 ? 'project' : 'projects'}.</p>}
    {error && <p role="alert" className="mt-3 text-xs text-danger">{error}</p>}
    {pending && <ConfirmModal open title={`${pending === 'stop' ? 'Stop' : 'Start'} Compose stack?`} body={`${stack.name} will affect only fresh, verified PoorCloud-owned containers on this daemon. Shared or external containers are never changed.`} confirmLabel={acting ? 'Working…' : pending === 'stop' ? 'Stop stack' : 'Start stack'} onConfirm={() => void action()} onClose={() => { if (!acting) setPending(undefined); }} />}
  </section>;
}
