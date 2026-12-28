import {useState} from 'react';
import {mergeEnvironmentEdits, reviewEnvironment, type EnvironmentSource} from '../lib/environment';

type Props = {
  sources: EnvironmentSource[];
  protectedKeys?: string[];
  endpointKeys?: string[];
  authorized?: boolean;
  onApply?: (values: Record<string, string>) => void;
};

export function EnvironmentReview({sources, protectedKeys = [], endpointKeys = [], authorized = false, onApply}: Props) {
  const [draft, setDraft] = useState('');
  const [error, setError] = useState('');
  const rows = reviewEnvironment(sources);
  const current = sources.find(source => source.source === 'Service')?.values ?? {};
  return <section className="space-y-3" aria-label="Environment review">
    <p className="text-muted">Effective values follow source order. Secret values are never shown. Environment edits require settings authorization.</p>
    <dl className="space-y-2">{rows.map(row => <div key={row.key} className="flex flex-wrap gap-x-3">
      <dt className="font-mono">{row.key}</dt><dd>{row.sources.length > 1 ? `${row.effectiveSource} overrides ${row.sources.slice(0, -1).join(', ')}` : row.effectiveSource}</dd>
    </div>)}</dl>
    {onApply && <>
      <label className="grid gap-1">Bulk non-secret edits (NAME=value)<textarea rows={3} className="panel-input font-mono" value={draft} disabled={!authorized} onChange={event => {setDraft(event.target.value); setError('');}} /></label>
      <button type="button" className="panel-button" disabled={!authorized || !draft.trim()} onClick={() => {
        try { onApply(mergeEnvironmentEdits(current, draft, protectedKeys, endpointKeys, authorized)); setDraft(''); setError(''); }
        catch (failure) { setError(String(failure)); }
      }}>Apply environment edits</button>
      {error && <p role="alert" className="text-bad-fg">{error}</p>}
    </>}
  </section>;
}
