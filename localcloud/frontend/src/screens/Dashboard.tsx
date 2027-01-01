import { Fragment, useEffect, useMemo, useState } from 'react';
import { ChevronDown, ChevronRight, Plus, Power } from 'lucide-react';
import { GetHostHistory, GetHostSample, GetSystemInfo, LoadConfig } from '../../wailsjs/go/main/App';
import type { core } from '../../wailsjs/go/models';
import { useLang } from '../i18n';
import type { useRecovery } from '../lib/useRecovery';
import type { ProjectState } from '../types';
import { indexDockerLinks } from '../lib/dockerLinks';
import { ConfirmModal } from '../components/ConfirmModal';

interface Props {
  recovery: ReturnType<typeof useRecovery>;
  sidebarOpen: boolean;
  projects: ProjectState[];
  onSelectProject: (projectID: string) => void;
  onStart: (projectID: string) => Promise<void>;
  onStop: (projectID: string) => void;
  onStopBatch: (ids: string[]) => Promise<void>;
  onRemove: (projectID: string) => void;
  onAddProject: () => void;
  onLogs: (projectID: string, serviceID?: string) => void;
}

const button = 'panel-button';
const toggle = (old: ReadonlySet<string>, id: string) => { const next = new Set(old); if (!next.delete(id)) next.add(id); return next; };
const amount = (v?: number) => Number.isFinite(v) && v! > 0 ? String(v) : '—';

export function Dashboard({ recovery, sidebarOpen, projects, onSelectProject, onStart, onStop, onStopBatch, onRemove, onAddProject, onLogs }: Props) {
  const { t, lang } = useLang();
  const text = (en: string, id: string) => lang === 'id' ? id : en;
  const dockerLinks = useMemo(() => indexDockerLinks(projects), [projects]);
  const [sample, setSample] = useState<core.HostSample>();
  const [history, setHistory] = useState<core.HostDayRollup[]>();
  const [historyFailed, setHistoryFailed] = useState(false);
  const [host, setHost] = useState<core.SystemInfo>();
  const [protection, setProtection] = useState<core.HostProtection>();
  const [query, setQuery] = useState('');
  const [delayDraft, setDelayDraft] = useState<number>();
  const [retryDraft, setRetryDraft] = useState<number>();
  const [expanded, setExpanded] = useState(new Set<string>());
  const [selected, setSelected] = useState(new Set<string>());
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState<{ kind: 'stop' | 'remove'; ids: string[] }>();
  useEffect(() => {
    let active = true;
    GetSystemInfo().then(value => { if (active) setHost(value); }).catch(() => {});
    LoadConfig().then(value => { if (active) setProtection(value?.hostProtection); }).catch(() => {});
    return () => { active = false; };
  }, []);
  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      if (!document.hidden) {
        try { const next = await GetHostSample(); if (!stopped) setSample(next); }
        catch { if (!stopped) setSample(undefined); }
      }
      if (!stopped) timer = setTimeout(poll, 1500);
    };
    void poll();
    return () => { stopped = true; clearTimeout(timer); };
  }, []);
  const visible = projects.filter(p => p.name?.toLowerCase().includes(query.trim().toLowerCase()) || !query.trim());
  const picked = projects.filter(p => selected.has(p.projectID));
  const active = (p: ProjectState) => ['running', 'partial'].includes(p.processStatus || p.status);
  const transitioning = (p: ProjectState) => ['starting', 'launching', 'stopping'].includes(p.processStatus || p.status);
  const runnable = picked.filter(p => !active(p) && !transitioning(p));
  const stoppable = picked.filter(p => active(p) || (p.processStatus || p.status) === 'starting' || p.status === 'launching');
  const run = async (operation: () => Promise<void>) => { setBusy(true); try { await operation(); } finally { setBusy(false); } };
  const state = (status?: string) => ({ running: t.statusRunning, stopped: t.statusStopped, partial: t.statusPartial, starting: t.starting, launching: t.starting, stopping: t.stopping, failed: t.statusError, error: t.statusError } as Record<string, string>)[status || ''] ?? status ?? '—';
  const allSelected = visible.length > 0 && visible.every(p => selected.has(p.projectID));
  const cpuWarning = !!protection?.cpuWarningPercent && typeof sample?.cpuPercent === 'number' && sample.cpuPercent >= protection.cpuWarningPercent;
  const memoryWarning = !!protection?.memoryWarningPercent && !!host?.totalRamMB && typeof sample?.memoryAvailableMB === 'number' && 100 * (1 - sample.memoryAvailableMB / host.totalRamMB) >= protection.memoryWarningPercent;
  return <main className={`workspace ${sidebarOpen ? 'rail-open' : ''}`}>
    <div className="page-frame panel-page">
      <header className="mb-4 flex flex-wrap items-start justify-between gap-3">
        <div><h1 className="text-2xl font-semibold">{text('Host overview', 'Ringkasan host')}</h1><p className="mt-1 text-sm text-muted">{host ? `${host.os} / ${host.arch} · ${t.projectsManaged(projects.length)}` : t.projectsManaged(projects.length)}</p></div>
        <div className="flex flex-wrap gap-2">
          <button className={button} onClick={onAddProject}><Plus size={16} aria-hidden />{t.addProject}</button>
          <button className={`${button} panel-primary`} aria-describedby="startup-help" onClick={recovery.start} disabled={recovery.busy || !recovery.selected.length} aria-busy={recovery.busy}><Power size={16} aria-hidden />{recovery.busy ? t.starting : t.bringOnline}</button>
        </div>
      </header>
      <dl className="panel-capacity" aria-label={text('Host capacity', 'Kapasitas host')}>
        <div><dt>{text('Logical CPUs', 'CPU logis')}</dt><dd>{amount(host?.cpuCores)}</dd><small className="text-muted">{typeof sample?.cpuPercent === 'number' ? `${sample.cpuPercent.toFixed(1)}% ${text('in use', 'terpakai')}` : sample?.cpuStatus === 'sampling' ? text('Sampling CPU…', 'Mengukur CPU…') : sample?.cpuStatus === 'unsupported' ? text('CPU monitoring unsupported', 'Pemantauan CPU tidak didukung') : text('CPU load unavailable', 'Beban CPU tidak tersedia')}</small></div>
        <div><dt>{text('Detected RAM', 'RAM terdeteksi')}</dt><dd>{host?.totalRamMB ? `${host.totalRamMB} MB` : '—'}</dd><small className="text-muted">{typeof sample?.memoryAvailableMB === 'number' ? `${sample.memoryAvailableMB} MB ${text('available', 'tersedia')}` : sample?.memoryStatus === 'unsupported' ? text('RAM monitoring unsupported', 'Pemantauan RAM tidak didukung') : text('Available RAM unknown', 'RAM tersedia tidak diketahui')}</small></div>
        <div><dt>{text('Managed projects running', 'Proyek berjalan')}</dt><dd>{projects.filter(active).length} / {projects.length}</dd></div>
      </dl>
      {dockerLinks.total > 0 && <p className="mt-2 flex flex-wrap gap-x-1 text-sm text-muted"><span>{text('Linked containers', 'Kontainer tertaut')}</span><span>{text(`${dockerLinks.total} linked · ${dockerLinks.shared} shared`, `${dockerLinks.total} tertaut · ${dockerLinks.shared} dibagikan`)}</span><span>{text('Host readings are OS-wide, not summed per link.', 'Pembacaan host berasal dari OS, bukan penjumlahan per tautan.')}</span></p>}
      {(cpuWarning || memoryWarning) && <p role="status" className="mt-2 text-sm text-warn-fg">
        {cpuWarning && text(`CPU usage reached ${protection?.cpuWarningPercent}% warning threshold.`, `Penggunaan CPU mencapai ambang ${protection?.cpuWarningPercent}%.`)}
        {cpuWarning && memoryWarning && ' '}
        {memoryWarning && text(`RAM usage reached ${protection?.memoryWarningPercent}% warning threshold.`, `Penggunaan RAM mencapai ambang ${protection?.memoryWarningPercent}%.`)}
      </p>}
      <details className="my-3 rounded-lg border border-line bg-surface p-3 text-sm" onToggle={e => {
        if (!e.currentTarget.open) return;
        setHistory(undefined);
        setHistoryFailed(false);
        GetHostHistory().then(days => setHistory(days ?? [])).catch(() => setHistoryFailed(true));
      }}>
        <summary className="cursor-pointer font-semibold">{text('Host history', 'Riwayat host')}</summary>
        {historyFailed ? <p role="status" className="mt-2 text-warn-fg">{text('Host history unavailable. Live readings still work.', 'Riwayat host tidak tersedia. Pembacaan langsung tetap berjalan.')}</p>
          : !history ? <p className="mt-2 text-muted">{text('Loading history…', 'Memuat riwayat…')}</p>
          : !history.length ? <p className="mt-2 text-muted">{text('No completed sampling interval yet.', 'Belum ada interval pengukuran lengkap.')}</p>
          : <table className="mt-2 w-full text-left">
            <caption className="pb-2 text-left text-muted">{text('Last seven UTC days · time-weighted mean / peak', 'Tujuh hari UTC terakhir · rata-rata berbobot waktu / puncak')}</caption>
            <thead><tr><th scope="col">{text('Day', 'Hari')}</th><th scope="col">CPU</th><th scope="col">{text('Available RAM', 'RAM tersedia')}</th></tr></thead>
            <tbody>{history.map(day => <tr key={day.dayStartMS} className="border-t border-line">
              <th scope="row" className="py-1 font-normal">{new Date(day.dayStartMS).toISOString().slice(0, 10)}</th>
              <td>{day.cpu.coverageMS ? `${day.cpu.mean.toFixed(1)}% / ${day.cpu.peak.toFixed(1)}%` : text('No CPU reading', 'Tidak ada data CPU')}</td>
              <td>{day.memoryAvailable.coverageMS ? `${Math.round(day.memoryAvailable.mean)} / ${Math.round(day.memoryAvailable.peak)} MB` : text('No RAM reading', 'Tidak ada data RAM')}</td>
            </tr>)}</tbody>
          </table>}
      </details>
      <section aria-labelledby="project-table-heading">
        <div className="my-3 flex flex-wrap items-center justify-between gap-2"><h2 id="project-table-heading" className="text-base font-semibold">{t.projectsLabel}</h2>
          <input type="search" className="panel-input" value={query} onChange={e => setQuery(e.target.value)} placeholder={text('Filter projects…', 'Saring proyek…')} aria-label={text('Filter projects', 'Saring proyek')} />
        </div>
        {!!picked.length && <div className="mb-2 flex flex-wrap items-center gap-2 text-sm">
          <span>{text(`${picked.length} selected`, `${picked.length} dipilih`)}</span>
          <button className={button} disabled={busy || !runnable.length} onClick={() => void run(async () => { for (const p of runnable) await onStart(p.projectID); })}>{t.startAction}</button>
          <button className={button} disabled={busy || !stoppable.length} onClick={() => setPending({ kind: 'stop', ids: stoppable.map(p => p.projectID) })}>{t.stopAction}</button>
          <button className={button} onClick={() => setSelected(new Set())}>{t.clear}</button>
        </div>}
        <div className="panel-table-scroll" tabIndex={0} role="region" aria-label={t.projectsLabel}>
          <table className="panel-table">
            <thead><tr><th><input type="checkbox" aria-label={text('Select visible projects', 'Pilih proyek yang terlihat')} checked={allSelected} disabled={!visible.length} onChange={e => setSelected(old => { const next = new Set(old); for (const p of visible) e.target.checked ? next.add(p.projectID) : next.delete(p.projectID); return next; })} /></th><th>{text('Project / service', 'Proyek / layanan')}</th><th>{text('Status', 'Status')}</th><th>CPU</th><th>RAM</th><th>{text('Port / access', 'Port / akses')}</th><th>{t.recoveryLabel}</th><th>{text('Actions', 'Tindakan')}</th></tr></thead>
            <tbody>{visible.map(p => {
              const id = p.projectID, name = p.name || t.untitled, isOpen = expanded.has(id), status = p.processStatus || p.status, feedback = recovery.feedback[id];
              const limits = p.config?.services;
              const limit = limits?.length ? limits.reduce((sum, s) => sum + s.memoryMB, 0) : p.memoryLimitMB;
              const cores = limits?.length ? limits.reduce((sum, s) => sum + s.cpuCores, 0) : p.cpuCores;
              const running = active(p);
              return <Fragment key={id}>
                <tr><td><input type="checkbox" checked={selected.has(id)} aria-label={text(`Select ${name} for batch actions`, `Pilih ${name} untuk tindakan massal`)} onChange={() => setSelected(old => toggle(old, id))} /></td>
                  <th scope="row"><div className="flex items-center gap-1">{!!p.services?.length && <button className="panel-icon" aria-label={text(`${isOpen ? 'Collapse' : 'Expand'} ${name}`, `${isOpen ? 'Tutup' : 'Buka'} ${name}`)} aria-expanded={isOpen} onClick={() => setExpanded(old => toggle(old, id))}>{isOpen ? <ChevronDown size={15} /> : <ChevronRight size={15} />}</button>}<button className="panel-link" onClick={() => onSelectProject(id)}>{name}</button></div>{feedback && <p className={`text-xs ${feedback.error ? 'text-bad-fg' : 'text-muted'}`} role="status">{feedback.message || t.recoveryRequested}</p>}{p.needsAttention && <p className="text-xs text-warn-fg">{p.attentionReason || t.projectNeedsAttention}</p>}</th>
                  <td className={status === 'partial' ? 'text-warn-fg' : ['failed', 'error'].includes(status) ? 'text-bad-fg' : running ? 'text-ok-fg' : 'text-muted'}>{state(status)}{running && p.healthStatus === 'unhealthy' && <small className="block text-bad-fg">{t.serverNoResponse}</small>}</td>
                  <td className="font-mono">{running && p.cpuAvailable !== false && Number.isFinite(p.cpuPercent) ? `${p.cpuPercent.toFixed(1)}%` : '—'}<small className="block text-muted">{amount(cores)} {text('core limit', 'batas inti')}</small></td>
                  <td className="font-mono">{running && p.ramAvailable !== false && Number.isFinite(p.ramMB) ? String(p.ramMB) : '—'} / {amount(limit)} MB</td>
                  <td><span className="font-mono">{amount(p.port)}</span><small className="block text-muted">{p.tunnelStatus === 'CONNECTED' ? t.tunnelConnected : p.config?.publishing?.mode === 'off' ? t.localOnly : p.tunnelStatus === 'FAILED' ? t.tunnelFailed : p.tunnelStatus ? p.tunnelStatus.toLowerCase() : '—'}</small></td>
                  <td><div className="flex flex-wrap items-center gap-2">
                    <select className="panel-input" aria-label={text(`Startup priority for ${name}`, `Prioritas mulai untuk ${name}`)} disabled={!recovery.settings || recovery.settingsBusy} value={recovery.settings?.projects?.find(member => member.projectID === id)?.priority ?? ''} onChange={e => void recovery.setPriority(id, e.target.value)}>
                      <option value="">{text('Off', 'Nonaktif')}</option><option value="critical">{text('Critical', 'Kritis')}</option><option value="high">{text('High', 'Tinggi')}</option><option value="normal">Normal</option><option value="low">{text('Low', 'Rendah')}</option>
                    </select>
                  </div></td>
                  <td><div className="flex flex-wrap gap-1"><button className={button} disabled={busy || transitioning(p)} onClick={() => running ? onStop(id) : void onStart(id)}>{running ? t.stopAction : t.startAction}</button><button className={button} onClick={() => onLogs(id)}>{text('Logs', 'Log')}</button><button className="panel-icon" aria-label={`${t.removeProject}: ${name}`} title={t.removeProject} onClick={() => setPending({ kind: 'remove', ids: [id] })}>×</button></div></td>
                </tr>
                {isOpen && p.services?.map(s => {
                  const cfg = limits?.find(c => c.serviceID === s.serviceID);
                  return <tr key={s.serviceID} className="panel-service"><td /><th scope="row"><span className="pl-6">{s.role}</span>{s.error && <small className="block text-bad-fg">{s.error}</small>}</th><td>{state(s.status)}<small className="block text-muted">{s.health}</small></td><td className="font-mono">{amount(cfg?.cpuCores)} {text('cap', 'batas')}</td><td className="font-mono">{amount(cfg?.memoryMB)} MB {text('cap', 'batas')}</td><td className="font-mono">{amount(s.port)}</td><td /><td><button className={button} aria-label={`${s.role} ${text('logs', 'log')}`} onClick={() => onLogs(id, s.serviceID)}>{text('Logs', 'Log')}</button></td></tr>;
                })}
              </Fragment>;
            })}</tbody>
          </table>
          {!visible.length && <p className="p-4 text-muted">{projects.length ? text('No matching projects.', 'Tidak ada proyek yang cocok.') : t.noProjectsTitle}</p>}
        </div>
      </section>
      <section aria-label={t.recoveryLabel} className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2 text-sm text-muted">
        <span>{text(`${recovery.selected.length} startup project${recovery.selected.length === 1 ? "" : "s"}`, `${recovery.selected.length} proyek otomatis`)}</span>
        <p id="startup-help" className="basis-full">{t.recoveryHint}</p>
        <label className="flex items-center gap-2"><input type="checkbox" checked={!!recovery.login} disabled={recovery.login === undefined} onChange={e => recovery.toggleLogin(e.target.checked)} />{t.loginRecovery}</label>
        {recovery.settings && <label className="flex items-center gap-2"><input type="checkbox" checked={!!recovery.settings.startMinimized} disabled={!recovery.login || recovery.settingsBusy} onChange={e => void recovery.saveSettings({startMinimized:e.target.checked})} />{text('Open minimized', 'Buka dalam keadaan diminimalkan')}</label>}
        {recovery.settings && <form className="flex flex-wrap items-center gap-2" onSubmit={e => {
          e.preventDefault();
          void recovery.saveSettings({
            ...(delayDraft === undefined ? {} : {delaySeconds: delayDraft}),
            ...(retryDraft === undefined ? {} : {retryLimit: retryDraft}),
          });
        }}>
          <label className="flex items-center gap-2">{text('Wait after sign-in (seconds)', 'Jeda setelah masuk (detik)')}<input className="panel-input w-20" type="number" min="0" max="300" required value={delayDraft === undefined ? recovery.settings.delaySeconds : Number.isNaN(delayDraft) ? '' : delayDraft} onChange={e => setDelayDraft(e.target.valueAsNumber)} /></label>
          <label className="flex items-center gap-2">{text('Retries per service (0 = off)', 'Percobaan ulang per layanan (0 = nonaktif)')}<input className="panel-input w-20" type="number" min="0" max="5" required value={retryDraft === undefined ? recovery.settings.retryLimit ?? 3 : Number.isNaN(retryDraft) ? '' : retryDraft} onChange={e => setRetryDraft(e.target.valueAsNumber)} /></label>
          <button type="submit" className={button} disabled={recovery.settingsBusy || (delayDraft ?? recovery.settings.delaySeconds) === recovery.settings.delaySeconds && (retryDraft ?? recovery.settings.retryLimit ?? 3) === (recovery.settings.retryLimit ?? 3)}>{text('Save startup settings', 'Simpan pengaturan mulai')}</button>
        </form>}
        {recovery.unattended && <button type="button" className={button} onClick={() => void recovery.cancel()}>{text('Cancel automatic start', 'Batalkan mulai otomatis')}</button>}
        {recovery.error && <p role="alert" className="basis-full text-bad-fg">{recovery.error}</p>}
      </section>
      <ConfirmModal open={!!pending} title={pending?.kind === 'remove' ? t.removeProject : t.stopAction}
        body={pending ? `${pending.kind === 'remove' ? text('Remove the project from PoorCloud?', 'Hapus proyek dari PoorCloud?') : t.confirmStopBody} ${projects.filter(p => pending.ids.includes(p.projectID)).map(p => p.name).join(', ')}` : ''}
        confirmLabel={pending?.kind === 'remove' ? t.removeProject : t.stopAction} onClose={() => setPending(undefined)}
        onConfirm={() => { if (pending?.kind === 'remove') onRemove(pending.ids[0]); else if (pending) void run(() => onStopBatch(pending.ids)); setPending(undefined); }} />
    </div>
  </main>;
}
