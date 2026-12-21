import { useEffect, useState } from 'react';
import { CancelOperation, GetOperation, InstallRuntime, RemoveManagedRuntime } from '../../wailsjs/go/main/App';
import type { operations, runtimes } from '../../wailsjs/go/models';
import type { ProjectState } from '../types';
import { ConfirmModal } from './ConfirmModal';
import { runtimeName, useRuntimeInventory } from './RuntimeSelection';

const operationKey = 'poorcloud.runtime-install';

export function RuntimeInventory({projects}: {projects: ProjectState[]}) {
  const inventory = useRuntimeInventory();
  const {catalog, candidates, catalogError, candidatesError, refresh} = inventory;
  const [operationID, setOperationID] = useState(() => sessionStorage.getItem(operationKey) ?? '');
  const [operation, setOperation] = useState<operations.OperationState>();
  const [pollRetry, setPollRetry] = useState(0);
  const [pollError, setPollError] = useState('');
  const [busy, setBusy] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [pending, setPending] = useState<{row:runtimes.RuntimeStatus; action:'install'|'remove'}>();
  const [message, setMessage] = useState('');
  const [error, setError] = useState('');
  const references = (id: string) => projects.flatMap(project => (project.config?.services ?? [])
    .filter(service => service.runtimeSelection?.source === 'managed' && service.runtimeSelection.catalogID === id)
    .map(service => `${project.name} / ${service.serviceID}`));

  useEffect(() => {
    if (!operationID) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const state = await GetOperation(operationID);
        if (!active) return;
        setOperation(state);
        if (state.status === 'running') {
          timer = setTimeout(poll, 500);
          return;
        }
        sessionStorage.removeItem(operationKey);
        setOperationID('');
        setCancelling(false);
        if (state.status === 'succeeded') setMessage('Verified runtime installed.');
        else setError(state.message || `Installation ${state.status}.`);
        refresh();
      } catch (err) {
        if (!active) return;
        setPollError(String(err));
        // Operation IDs belong to the running engine, not a previous app session.
        if (String(err).includes(`operation ${operationID} not found`)) {
          sessionStorage.removeItem(operationKey);
          setOperationID('');
          setCancelling(false);
          refresh();
        }
      }
    };
    void poll();
    return () => { active = false; clearTimeout(timer); };
  }, [operationID,pollRetry,refresh]);

  const apply = async () => {
    if (!pending || busy || operationID) return;
    const {row,action} = pending;
    setPending(undefined);
    setBusy(true);
    setMessage('');
    setError('');
    setPollError('');
    try {
      const id = row.catalogEntry.id;
      if (action === 'install') {
        const next = await InstallRuntime(id);
        sessionStorage.setItem(operationKey, next.id);
        setOperation(next);
        setOperationID(next.id);
      } else {
        await RemoveManagedRuntime(id);
        setMessage('Managed runtime removed. Saved selections were not changed.');
        refresh();
      }
    } catch (err) {
      setError(String(err));
      refresh();
    } finally {
      setBusy(false);
    }
  };
  const cancel = async () => {
    setCancelling(true);
    setError('');
    try { await CancelOperation(operationID); }
    catch (err) { setError(String(err)); setCancelling(false); }
  };
  const hostRows = catalog?.filter(row=>row.available || row.installed) ?? [];
  const otherRows = catalog?.filter(row=>!row.available && !row.installed) ?? [];
  const pendingRefs = pending ? references(pending.row.catalogEntry.id) : [];
  const pendingLabel = pending ? `${runtimeName(pending.row.catalogEntry.product)} ${pending.row.catalogEntry.version}` : '';

  return <div className="space-y-4">
    <div className="flex flex-wrap items-start justify-between gap-2">
      <div><h2 className="text-lg font-semibold">Runtimes</h2><p className="text-muted">Install verified versions for individual services without changing system PATH.</p></div>
      <button type="button" className="panel-button" onClick={refresh} disabled={busy}>Refresh inventory</button>
    </div>
    <section className="rounded-xl border border-line bg-surface p-4 space-y-3">
      <h3 className="font-semibold">Managed versions</h3>
      {operationID && <div className="space-y-2 rounded-lg bg-raised p-3" role="status">
        <p>{cancelling ? 'Cancel requested. Waiting for installation to stop…' : `Installing ${operation?.runtimeCatalogID ?? 'runtime'} · ${operation?.phase ?? 'checking status'}…`}</p>
        <button type="button" className="panel-button" disabled={cancelling} onClick={()=>void cancel()}>Cancel installation</button>
        {pollError && <button type="button" className="panel-button ml-2" onClick={()=>{setPollError('');setPollRetry(old=>old+1);}}>Retry status</button>}
      </div>}
      {message && <p role="status" className="text-ok-fg">{message}</p>}
      {(error || pollError) && <p role="alert" className="break-words text-bad-fg">{error || pollError}</p>}
      {catalogError ? <p role="alert" className="text-bad-fg">Cannot load catalog: {catalogError}</p> : !catalog ? <p role="status" className="text-muted">Loading catalog…</p> : !hostRows.length ? <p className="text-muted">No managed version for this host.</p> : <ul className="divide-y divide-line">
        {hostRows.map(row => {
          const entry = row.catalogEntry;
          const refs = references(entry.id);
          const label = `${runtimeName(entry.product)} ${entry.version}`;
          return <li key={entry.id} className="flex flex-wrap items-start justify-between gap-3 py-3">
            <div className="min-w-0 flex-1 basis-52 space-y-1">
              <p className="font-medium">{label} <span className="text-xs font-normal text-muted">{row.inUse?'In use':row.installed?'Installed':row.available?'Not installed':'Unavailable'}</span></p>
              <p className="text-xs text-muted">{entry.os} / {entry.arch}{entry.libcRequirement ? ` · ${entry.libcRequirement}` : ''}{entry.cpuRequirement ? ` · ${entry.cpuRequirement}` : ''}</p>
              {row.installed && <><p className="break-all font-mono text-xs">{row.installedPath}</p><p className="text-muted">{(row.diskSizeBytes / 1048576).toFixed(1)} MiB on disk</p></>}
              {refs.length > 0 && <p className="text-warn-fg">Referenced by: {refs.join(', ')}</p>}
              {row.inUse && <p className="text-muted">Active runtime lease. Stop all dependent runs and builds before removal.</p>}
            </div>
            {row.installed ? <button type="button" className="panel-button text-bad-fg" aria-label={`Remove ${label}`} disabled={busy || !!operationID || row.inUse} onClick={()=>setPending({row,action:'remove'})}>Remove</button> : <button type="button" className="panel-button" aria-label={`Install ${label}`} disabled={busy || !!operationID || !row.available || row.inUse} onClick={()=>setPending({row,action:'install'})}>Install</button>}
          </li>;
        })}
      </ul>}
      {!!otherRows.length && <details className="text-muted"><summary className="cursor-pointer">Unavailable on this host ({otherRows.length})</summary><ul className="mt-2 space-y-1">{otherRows.map(row=><li key={row.catalogEntry.id}>{runtimeName(row.catalogEntry.product)} {row.catalogEntry.version} · {row.catalogEntry.os} / {row.catalogEntry.arch}</li>)}</ul></details>}
      <p className="text-xs text-muted">Hosted PHP requires verified FrankenPHP on Linux x64, not PHP CLI. A detected version does not guarantee every project prerequisite is met.</p>
    </section>
    <section className="rounded-xl border border-line bg-surface p-4 space-y-3">
      <h3 className="font-semibold">Detected system runtimes</h3>
      <p className="text-muted">System runtime selection follows the engine's executable resolution. PoorCloud does not install or remove system runtimes here.</p>
      {candidatesError ? <p role="alert" className="text-bad-fg">System detection failed: {candidatesError}</p> : !candidates ? <p role="status" className="text-muted">Detecting system versions…</p> : !candidates.length ? <p className="text-muted">No system runtime detected.</p> : <ul className="divide-y divide-line">{candidates.map(row=><li key={`${row.product}:${row.path}`} className="py-2"><p>{runtimeName(row.product)} {row.version}</p><p className="break-all font-mono text-xs text-muted">{row.path}</p></li>)}</ul>}
    </section>
    <ConfirmModal open={!!pending} title={`${pending?.action === 'remove' ? 'Remove' : 'Install'} ${pendingLabel}?`} body={pending?.action === 'remove' ? `Only the managed installation is removed. Active leases block removal. ${pendingRefs.length ? `Saved projects reference this version: ${pendingRefs.join(', ')}. ` : 'No saved references are currently known. '}Stopped projects referencing it cannot launch until you reinstall or change their runtime.` : 'Download the pinned catalog version, verify its checksum, and install in PoorCloud storage. System PATH is unchanged.'} confirmLabel={pending?.action === 'remove' ? 'Remove version' : 'Install version'} onConfirm={()=>void apply()} onClose={()=>setPending(undefined)}/>
  </div>;
}
