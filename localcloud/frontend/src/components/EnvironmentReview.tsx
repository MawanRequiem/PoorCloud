import {useState} from 'react';
import {useLang} from '../i18n';
import {mergeEnvironmentEdits, reviewEnvironment, type EnvironmentSource} from '../lib/environment';

type Props = {
  sources: EnvironmentSource[];
  protectedKeys?: string[];
  endpointKeys?: string[];
  authorized?: boolean;
  onApply?: (values: Record<string, string>) => void;
};

export function EnvironmentReview({sources, protectedKeys = [], endpointKeys = [], authorized = false, onApply}: Props) {
  const {lang} = useLang();
  const text = (en: string, id: string) => lang === 'id' ? id : en;
  const sourceLabel = (source: string) => ({Global: 'Global', Project: text('Project', 'Proyek'), Service: text('Service', 'Layanan'), Credential: text('Credential', 'Kredensial'), Endpoint: 'Endpoint'}[source] ?? source);
  const [draft, setDraft] = useState('');
  const [error, setError] = useState('');
  const rows = reviewEnvironment(sources);
  const current = sources.find(source => source.source === 'Service')?.values ?? {};
  return <section className="space-y-3" aria-label={text('Environment review', 'Tinjauan lingkungan')}>
    <p className="text-muted">{text('Effective values follow source order. Secret values are never shown. Environment edits require settings authorization.', 'Nilai efektif mengikuti urutan sumber. Nilai rahasia tidak pernah ditampilkan. Pengeditan lingkungan memerlukan otorisasi pengaturan.')}</p>
    <dl className="space-y-2">{rows.map(row => <div key={row.key} className="flex flex-wrap gap-x-3">
      <dt className="font-mono">{row.key}</dt><dd>{row.sources.length > 1 ? `${sourceLabel(row.effectiveSource)} ${text('overrides', 'menggantikan')} ${row.sources.slice(0, -1).map(sourceLabel).join(', ')}` : sourceLabel(row.effectiveSource)}</dd>
    </div>)}</dl>
    {onApply && <>
      <label className="grid gap-1">{text('Bulk non-secret edits (NAME=value)', 'Edit massal nonrahasia (NAMA=nilai)')}<textarea rows={3} className="panel-input font-mono" value={draft} disabled={!authorized} onChange={event => {setDraft(event.target.value); setError('');}} /></label>
      <button type="button" className="panel-button" disabled={!authorized || !draft.trim()} onClick={() => {
        try { onApply(mergeEnvironmentEdits(current, draft, protectedKeys, endpointKeys, authorized)); setDraft(''); setError(''); }
        catch (failure) { setError(String(failure)); }
      }}>{text('Apply environment edits', 'Terapkan pengeditan lingkungan')}</button>
      {error && <p role="alert" className="text-bad-fg">{error}</p>}
    </>}
  </section>;
}
