import React, { useState } from "react";
import type { core } from "../../wailsjs/go/models";

export type ServiceHistoryWindow = "fiveMinutes" | "oneHour" | "twentyFourHours" | "sevenDays";
type Bucket = core.ServiceHistoryBucket;
export type ServiceHistoryData = core.ServiceHistory;

const windows: { id: ServiceHistoryWindow; label: string; resolution: string }[] = [
  { id: "fiveMinutes", label: "5 minutes", resolution: "1s" },
  { id: "oneHour", label: "1 hour", resolution: "10s" },
  { id: "twentyFourHours", label: "24 hours", resolution: "1m" },
  { id: "sevenDays", label: "7 days", resolution: "5m" },
];

interface Props {
  serviceID: string;
  history?: ServiceHistoryData;
  loading?: boolean;
  error?: string;
  onClose?: () => void;
}

function metric(value: core.MetricRollup, unit: string) {
return value.coverageMS > 0
? `${value.mean.toFixed(unit === "%" ? 1 : 0)}${unit} mean · ${value.peak.toFixed(unit === "%" ? 1 : 0)}${unit} peak`
: "Unavailable";
}

export const ServiceHistory: React.FC<Props> = ({ serviceID, history, loading, error, onClose }) => {
  const [selected, setSelected] = useState<ServiceHistoryWindow>("fiveMinutes");
  const buckets = history?.[selected] ?? [];
  const observed = buckets.some(bucket => bucket.cpu.coverageMS || bucket.memory.coverageMS);
  return <section aria-label={`${serviceID} service history`} className="my-3 space-y-3 border-t border-line pt-3">
    <header className="flex flex-wrap items-center justify-between gap-2">
      <h3 className="font-semibold">{serviceID} · service history</h3>
      {onClose && <button type="button" className="panel-button" onClick={onClose}>Close history</button>}
    </header>
    <nav aria-label="History range" className="flex flex-wrap gap-2">
      {windows.map(window => <button key={window.id} type="button" aria-pressed={selected === window.id} className="panel-button" onClick={() => setSelected(window.id)}>{window.label}</button>)}
    </nav>
    {error ? <p role="alert" className="text-warn-fg">History unavailable: {error}</p>
      : loading ? <p role="status">Loading measured history…</p>
      : !history ? <p className="text-muted">No history loaded.</p>
      : <>
        <p className="text-xs text-muted">Each bucket is {windows.find(window => window.id === selected)?.resolution}. Blank means no measured interval; gaps and run changes are never interpolated. CPU: 100% = one core.</p>
        {!observed ? <p className="text-muted">No measured intervals in this range.</p> : <ol className="max-h-72 divide-y divide-line overflow-auto">
          {buckets.map(bucket => <li key={bucket.startMS} className="grid grid-cols-[minmax(6rem,1fr)_minmax(9rem,2fr)_minmax(9rem,2fr)] gap-2 py-1 text-xs tabular-nums">
            <time dateTime={new Date(bucket.startMS).toISOString()} className="text-muted">{new Date(bucket.startMS).toLocaleString()}</time>
            <span>CPU {metric(bucket.cpu, "%")}</span><span>RAM {metric(bucket.memory, "MB")}</span>
          </li>)}
        </ol>}
      </>}
  </section>;
};

export default ServiceHistory;
