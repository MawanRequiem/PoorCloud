import { useMemo, useState, type PointerEvent } from 'react';
import { ChevronDown, ChevronUp, Pin } from 'lucide-react';
import { useLang } from '../i18n';
import type { ProjectState } from '../types';
import { LogTerminal, type LogScope } from './LogTerminal';

interface Props {
  projects: ProjectState[];
  projectID?: string;
  serviceID?: string;
  closed: boolean;
  onToggle: () => void;
  onServiceChange: (serviceID?: string) => void;
}

export function ConsoleDock({ projects, projectID, serviceID, closed, onToggle, onServiceChange }: Props) {
  const { lang, t } = useLang();
  const text = (en: string, id: string) => lang === 'id' ? id : en;
  const [height, setHeight] = useState(236);
  const [pinned, setPinned] = useState<{ scope?: LogScope }>();
  const scope = pinned ? pinned.scope : projectID ? { projectID, serviceID } : undefined;
  const project = projects.find(p => p.projectID === scope?.projectID);
  const projectIDs = useMemo(() => projects.map(p => p.projectID).sort(), [projects]);
  const names = useMemo(() => new Map(projects.map(p => [p.projectID, p.name])), [projects]);
  const source = project?.name ?? (scope ? text('Removed project', 'Proyek dihapus') : text('All projects', 'Semua proyek'));
  const size = (n: number) => setHeight(Math.max(160, Math.min(n, Math.floor(window.innerHeight * .65))));
  const begin = (e: PointerEvent<HTMLDivElement>) => {
    if (closed || e.button !== 0) return;
    e.preventDefault();
    e.currentTarget.setPointerCapture(e.pointerId);
  };
  return <section className="panel-console" aria-label={t.terminalTitle} style={closed ? undefined : { height: `min(${height}px, 65dvh)` }}>
    {!closed && <div role="separator" aria-label={text('Resize console', 'Ubah ukuran konsol')} aria-orientation="horizontal" aria-valuenow={height} tabIndex={0} className="panel-grip"
      onPointerDown={begin} onPointerMove={e => { if (e.currentTarget.hasPointerCapture(e.pointerId)) size(window.innerHeight - e.clientY); }}
      onKeyDown={e => { if (e.key === 'ArrowUp' || e.key === 'ArrowDown') { e.preventDefault(); size(height + (e.key === 'ArrowUp' ? 24 : -24)); } }} />}
    <div className="panel-console-title">
      <button className="panel-button" aria-expanded={!closed} aria-controls="persistent-console" onClick={onToggle}>
        {closed ? <ChevronUp size={15} /> : <ChevronDown size={15} />}{t.terminalTitle}
      </button>
      <span className="truncate text-sm text-muted" title={source}>{source}</span>
      <button className="panel-icon ml-auto" aria-pressed={!!pinned} aria-label={text('Pin log source', 'Sematkan sumber log')} title={text('Pin log source', 'Sematkan sumber log')} onClick={() => setPinned(pinned ? undefined : { scope })}><Pin size={15} /></button>
      {!!project?.services?.length && <select className="panel-input" aria-label={text('Log service', 'Layanan log')} value={scope?.serviceID ?? ''}
        onChange={e => { const id = e.target.value || undefined; if (pinned) setPinned({ scope: { projectID: project.projectID, serviceID: id } }); else onServiceChange(id); }}>
        <option value="">{text('All services', 'Semua layanan')}</option>
        {project.services.map(s => <option key={s.serviceID} value={s.serviceID}>{s.role}</option>)}
      </select>}
    </div>
    <div className={`min-h-0 flex-1 ${closed ? "hidden" : "flex"}`} id="persistent-console" hidden={closed}>
      <LogTerminal key={JSON.stringify(scope ?? null)} scope={scope} projectIDs={projectIDs} names={names} hidden={closed} />
    </div>
  </section>;
}
