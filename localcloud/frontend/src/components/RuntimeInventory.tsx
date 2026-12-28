import { useEffect, useState } from 'react';
import { CancelOperation, GetOperation, InstallRuntime, RemoveManagedRuntime } from '../../wailsjs/go/main/App';
import type { operations, runtimes } from '../../wailsjs/go/models';
import type { ProjectState } from '../types';
import { ConfirmModal } from './ConfirmModal';
import { useLang } from '../i18n';
import { runtimeName, useRuntimeInventory } from './RuntimeSelection';

const operationKey = 'poorcloud.runtime-install';

export function RuntimeInventory({projects}: {projects: ProjectState[]}) {
  const {lang} = useLang();
  const id = { title: 'Runtime', intro: 'Pasang versi terverifikasi untuk setiap layanan tanpa mengubah PATH sistem.', refresh: 'Segarkan inventaris', managed: 'Versi terkelola', cancelInstall: 'Batalkan instalasi', cancelRequested: 'Permintaan pembatalan dikirim. Menunggu instalasi berhenti…', installing: 'Memasang', checking: 'memeriksa status', retry: 'Coba lagi', verified: 'Runtime terverifikasi telah terpasang.', removed: 'Runtime terkelola dihapus. Pilihan tersimpan tidak berubah.', catalogError: 'Tidak dapat memuat katalog:', loading: 'Memuat katalog…', noHost: 'Tidak ada versi terkelola untuk host ini.', inUse: 'Sedang digunakan', installed: 'Terpasang', notInstalled: 'Belum terpasang', unavailable: 'Tidak tersedia', mib: 'MiB di disk', referenced: 'Dirujuk oleh:', lease: 'Runtime sedang dipakai. Hentikan semua proses dan build terkait sebelum menghapus.', remove: 'Hapus', install: 'Pasang', unavailableHost: 'Tidak tersedia di host ini', php: 'PHP yang di-host memerlukan FrankenPHP terverifikasi di Linux x64, bukan PHP CLI. Versi yang terdeteksi tidak menjamin semua prasyarat proyek terpenuhi.', detected: 'Runtime sistem terdeteksi', systemInfo: 'Pemilihan runtime sistem mengikuti resolusi executable engine. PoorCloud tidak memasang atau menghapus runtime sistem di sini.', detectError: 'Deteksi sistem gagal:', detecting: 'Mendeteksi versi sistem…', noSystem: 'Runtime sistem tidak terdeteksi.', removeTitle: 'Hapus', installTitle: 'Pasang', removeBody: 'Hanya instalasi terkelola yang dihapus. Runtime yang sedang dipakai tidak dapat dihapus. ', savedRefs: 'Proyek tersimpan merujuk versi ini:', noRefs: 'Tidak ada referensi tersimpan saat ini.', removeTail: 'Proyek berhenti yang merujuk versi ini tidak dapat dijalankan sampai Anda memasang ulang atau mengganti runtime.', installBody: 'Unduh versi katalog yang dipatok, verifikasi checksum, lalu pasang di penyimpanan PoorCloud. PATH sistem tidak berubah.', removeVersion: 'Hapus versi', installVersion: 'Pasang versi'   };
  const en = { title: 'Runtimes', intro: 'Install verified versions for individual services without changing system PATH.', refresh: 'Refresh inventory', managed: 'Managed versions', cancelInstall: 'Cancel installation', cancelRequested: 'Cancel requested. Waiting for installation to stop…', installing: 'Installing', checking: 'checking status', retry: 'Retry status', verified: 'Verified runtime installed.', removed: 'Managed runtime removed. Saved selections were not changed.', catalogError: 'Cannot load catalog:', loading: 'Loading catalog…', noHost: 'No managed version for this host.', inUse: 'In use', installed: 'Installed', notInstalled: 'Not installed', unavailable: 'Unavailable', mib: 'MiB on disk', referenced: 'Referenced by:', lease: 'Active runtime lease. Stop all dependent runs and builds before removal.', remove: 'Remove', install: 'Install', unavailableHost: 'Unavailable on this host', php: 'Hosted PHP requires verified FrankenPHP on Linux x64, not PHP CLI. A detected version does not guarantee every project prerequisite is met.', detected: 'Detected system runtimes', systemInfo: "System runtime selection follows the engine's executable resolution. PoorCloud does not install or remove system runtimes here.", detectError: 'System detection failed:', detecting: 'Detecting system versions…', noSystem: 'No system runtime detected.', removeTitle: 'Remove', installTitle: 'Install', removeBody: 'Only the managed installation is removed. Active leases block removal. ', savedRefs: 'Saved projects reference this version:', noRefs: 'No saved references are currently known.', removeTail: 'Stopped projects referencing it cannot launch until you reinstall or change their runtime.', installBody: 'Download the pinned catalog version, verify its checksum, and install in PoorCloud storage. System PATH is unchanged.', removeVersion: 'Remove version', installVersion: 'Install version' };
  const copy = lang === 'id' ? id : en;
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
        if (state.status === 'succeeded') setMessage(copy.verified);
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
        setMessage(copy.removed);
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
      <div><h2 className="text-lg font-semibold">{copy.title}</h2><p className="text-muted">{copy.intro}</p></div>
      <button type="button" className="panel-button" onClick={refresh} disabled={busy}>{copy.refresh}</button>
    </div>
    <section className="rounded-xl border border-line bg-surface p-4 space-y-3">
      <h3 className="font-semibold">{copy.managed}</h3>
      {operationID && <div className="space-y-2 rounded-lg bg-raised p-3" role="status">
        <p>{cancelling ? copy.cancelRequested : `${copy.installing} ${operation?.runtimeCatalogID ?? copy.checking}…`}</p>
        <button type="button" className="panel-button" disabled={cancelling} onClick={()=>void cancel()}>{copy.cancelInstall}</button>
        {pollError && <button type="button" className="panel-button ml-2" onClick={()=>{setPollError('');setPollRetry(old=>old+1);}}>{copy.retry}</button>}
      </div>}
      {message && <p role="status" className="text-ok-fg">{message}</p>}
      {(error || pollError) && <p role="alert" className="break-words text-bad-fg">{error || pollError}</p>}
      {catalogError ? <p role="alert" className="text-bad-fg">{copy.catalogError} {catalogError}</p> : !catalog ? <p role="status" className="text-muted">{copy.loading}</p> : !hostRows.length ? <p className="text-muted">{copy.noHost}</p> : <ul className="divide-y divide-line">
        {hostRows.map(row => {
          const entry = row.catalogEntry;
          const refs = references(entry.id);
          const label = `${runtimeName(entry.product)} ${entry.version}`;
          return <li key={entry.id} className="flex flex-wrap items-start justify-between gap-3 py-3">
            <div className="min-w-0 flex-1 basis-52 space-y-1">
              <p className="font-medium">{label} <span className="text-xs font-normal text-muted">{row.inUse ? copy.inUse : row.installed ? copy.installed : row.available ? copy.notInstalled : copy.unavailable}</span></p>
              <p className="text-xs text-muted">{entry.os} / {entry.arch}{entry.libcRequirement ? ` · ${entry.libcRequirement}` : ''}{entry.cpuRequirement ? ` · ${entry.cpuRequirement}` : ''}</p>
              {row.installed && <><p className="break-all font-mono text-xs">{row.installedPath}</p><p className="text-muted">{(row.diskSizeBytes / 1048576).toFixed(1)} {copy.mib}</p></>}
              {refs.length > 0 && <p className="text-warn-fg">{copy.referenced} {refs.join(', ')}</p>}
              {row.inUse && <p className="text-muted">{copy.lease}</p>}
            </div>
            {row.installed ? <button type="button" className="panel-button text-bad-fg" aria-label={`${copy.remove} ${label}`} disabled={busy || !!operationID || row.inUse} onClick={()=>setPending({row,action:'remove'})}>{copy.remove}</button> : <button type="button" className="panel-button" aria-label={`${copy.install} ${label}`} disabled={busy || !!operationID || !row.available || row.inUse} onClick={()=>setPending({row,action:'install'})}>{copy.install}</button>}
          </li>;
        })}
      </ul>}
      {!!otherRows.length && <details className="text-muted"><summary className="cursor-pointer">{copy.unavailableHost} ({otherRows.length})</summary><ul className="mt-2 space-y-1">{otherRows.map(row=><li key={row.catalogEntry.id}>{runtimeName(row.catalogEntry.product)} {row.catalogEntry.version} · {row.catalogEntry.os} / {row.catalogEntry.arch}</li>)}</ul></details>}
      <p className="text-xs text-muted">{copy.php}</p>
    </section>
    <section className="rounded-xl border border-line bg-surface p-4 space-y-3">
      <h3 className="font-semibold">{copy.detected}</h3>
      <p className="text-muted">{copy.systemInfo}</p>
      {candidatesError ? <p role="alert" className="text-bad-fg">{copy.detectError} {candidatesError}</p> : !candidates ? <p role="status" className="text-muted">{copy.detecting}</p> : !candidates.length ? <p className="text-muted">{copy.noSystem}</p> : <ul className="divide-y divide-line">{candidates.map(row=><li key={`${row.product}:${row.path}`} className="py-2"><p>{runtimeName(row.product)} {row.version}</p><p className="break-all font-mono text-xs text-muted">{row.path}</p></li>)}</ul>}
    </section>
    <ConfirmModal open={!!pending} title={`${pending?.action === 'remove' ? copy.removeTitle : copy.installTitle} ${pendingLabel}?`} body={pending?.action === 'remove' ? `${copy.removeBody}${pendingRefs.length ? `${copy.savedRefs} ${pendingRefs.join(', ')}. ` : `${copy.noRefs} `}${copy.removeTail}` : copy.installBody} confirmLabel={pending?.action === 'remove' ? copy.removeVersion : copy.installVersion} onConfirm={()=>void apply()} onClose={()=>setPending(undefined)}/>
  </div>;
}
