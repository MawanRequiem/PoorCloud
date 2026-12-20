import { ArrowDownToLine, Download, Search, Terminal, Trash2 } from "lucide-react";
import React, { useState, useEffect, useRef } from "react";
import { FixedSizeList } from "react-window";
import { EventsOn } from "../../wailsjs/runtime/runtime";
import { GetProjectLogs, GetServiceLogs } from "../../wailsjs/go/main/App";
import { useT } from "../i18n";

interface LogEntry {
  raw: string;
  timestamp: string;
  seq?: number;
  source?: string;
}

export const mergeLogs = (history:LogEntry[],live:LogEntry[]):LogEntry[] => {
 const seen=new Set<number>();return [...history,...live].filter(entry=>{if(entry.seq===undefined)return true;if(seen.has(entry.seq))return false;seen.add(entry.seq);return true}).sort((a,b)=>(a.seq??Number.MAX_SAFE_INTEGER)-(b.seq??Number.MAX_SAFE_INTEGER)).slice(-1000);
};

const parseLogLine = (line: string, timestamp?: number): LogEntry => {
  const now = new Date(timestamp ?? Date.now());
  const timeStr = now.toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
  return { raw: line, timestamp: timeStr };
};

const LogLine: React.FC<{ style: React.CSSProperties; entry: LogEntry }> = ({
  style,
  entry,
}) => {
  if (!entry) return null;

  const getLineColor = (text: string) => {
    if (/\b(200|201|304)\b/.test(text)) return "text-ok-fg font-medium";
    if (/\b(404|500|503)\b/i.test(text) || /error|failed|exception/i.test(text)) return "text-bad-fg font-semibold";
    if (/warn|warning/i.test(text)) return "text-warn-fg font-medium";
    return "text-fg";
  };

  const copyLine = () => {
    void navigator.clipboard?.writeText(entry.raw).catch(() => {});
  };

  return (
    <button type="button"
      style={style}
      onClick={copyLine}
      title="Click to copy log line"
      className="flex gap-3 px-3 text-left font-mono text-xs leading-7 overflow-x-auto whitespace-pre hover:bg-raised transition-colors cursor-pointer focus-visible:-outline-offset-2"
    >
      <span className="text-muted tabular-nums select-none min-w-[60px] shrink-0">{entry.timestamp}</span>
      {entry.source && <span className="shrink-0 text-accent">{entry.source}</span>}
      <span className={getLineColor(entry.raw)}>{entry.raw}</span>
    </button>
  );
};

export interface LogScope { projectID: string; serviceID?: string }
interface LogTerminalProps {
  scope?: LogScope;
  projectIDs: readonly string[];
  names: ReadonlyMap<string, string>;
  hidden?: boolean;
}

export function LogTerminal({ scope, projectIDs, names, hidden }: LogTerminalProps) {
  const t = useT();
  const [logs, setLogs] = useState<LogEntry[]>([]);
  const [query, setQuery] = useState("");
  const listRef = useRef<FixedSizeList>(null);
  const [autoScroll, setAutoScroll] = useState(true);
  const containerRef = useRef<HTMLDivElement>(null);
  const [height, setHeight] = useState(250);

  useEffect(() => {
    if (containerRef.current && typeof ResizeObserver !== "undefined") {
      const resizeObserver = new ResizeObserver((entries) => {
        for (let entry of entries) {
          setHeight(Math.max(1, entry.contentRect.height));
        }
      });
      resizeObserver.observe(containerRef.current);
      return () => resizeObserver.disconnect();
    }
  }, []);

  const label = useRef(names);
  label.current = names;
  const id = scope?.projectID, service = scope?.serviceID;
  const sourceKey = JSON.stringify(id ? [id] : projectIDs);
  const clearPendingHistory = useRef(() => {});
  const [historyFailed, setHistoryFailed] = useState(false);
  useEffect(() => {
    let cancelled = false;
    let cleared = false;
    clearPendingHistory.current = () => { cleared = true; };
    setLogs([]);
    setHistoryFailed(false);
    const format = (projectID: string, e: { text: string; seq?: number; timestamp?: number; serviceId?: string }, serviceID?: string) => ({
      ...parseLogLine(e.text, e.timestamp), seq: e.seq,
      source: [label.current.get(projectID) ?? projectID, e.serviceId || serviceID].filter(Boolean).join(' / '),
    });
    const unsubscribe = EventsOn('process-log', (data: { projectID: string; serviceID?: string; lines?: string[]; entries?: {text:string;seq:number;timestamp:number;serviceId?:string}[] }) => {
      if (id && data.projectID !== id || service && data.serviceID !== service) return;
      const incoming = data.entries?.length ? data.entries.map(e => format(data.projectID,e,data.serviceID)) : (data.lines || []).map(text => format(data.projectID,{text},data.serviceID));
      setLogs(prev => mergeLogs(prev, incoming));
    });
    void (async () => {
      for (const projectID of JSON.parse(sourceKey) as string[]) {
        if (cancelled) break;
        try {
          const history = await (service ? GetServiceLogs(projectID, service) : GetProjectLogs(projectID));
          if (!cancelled && !cleared && history?.length) setLogs(prev => mergeLogs(history.map(e => format(projectID,e,service)), prev));
        } catch { if (!cancelled) setHistoryFailed(true); }
      }
    })();
    return () => { cancelled = true; unsubscribe(); };
  }, [id, service, sourceKey]);

  useEffect(() => {
    if (autoScroll && listRef.current && visible.length > 0) {
      listRef.current.scrollToItem(visible.length - 1, "end");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [logs, autoScroll, query, hidden]);

  const handleClear = () => { clearPendingHistory.current(); setLogs([]); };

  const handleExport = () => {
    if (logs.length === 0) return;
    const body = logs.map((l) => `[${l.timestamp}] ${l.source ? `[${l.source}] ` : ""}${l.raw}`).join("\n");
    const blob = new Blob([body], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `localcloud-${id || "logs"}-${new Date().toISOString().slice(0, 10)}.log`;
    a.click();
    URL.revokeObjectURL(url);
  };

  // Search filters what is rendered; the buffer itself stays intact.
  const visible = query.trim()
    ? logs.filter((l) => `${l.source ?? ""} ${l.raw}`.toLowerCase().includes(query.trim().toLowerCase()))
    : logs;

  const control = "inline-flex min-h-8 items-center gap-1 rounded-md border border-line bg-surface px-2 text-[13px] font-medium transition-colors hover:border-line-strong disabled:opacity-50";
  return (
    <div className="flex min-h-0 w-full flex-1 flex-col overflow-hidden border-t border-line bg-surface">
      <div className="flex flex-wrap items-center gap-2 border-b border-line px-2 py-1">
        <h2 className="mr-2 flex items-center gap-2 text-sm font-semibold">
          <Terminal className="size-4 text-muted" aria-hidden /> {t.terminalTitle}
          <span className="font-mono text-xs font-normal tabular-nums text-muted">{visible.length}{query.trim() && ` / ${logs.length}`}</span>
        </h2>
        <div className="relative min-w-0 flex-1 basis-28">
          <Search className="pointer-events-none absolute left-3 top-2 size-4 text-muted" aria-hidden />
          <input type="search" value={query} onChange={e => setQuery(e.target.value)} placeholder={t.searchLogs} aria-label={t.searchLogs}
            className="h-8 w-full rounded-md border border-line bg-bg pl-8 pr-2 text-[13px] text-fg placeholder:text-muted focus:border-accent" />
        </div>
        <button className={`${control} aria-pressed:border-accent/40 aria-pressed:text-accent`} aria-pressed={autoScroll} aria-label={autoScroll ? t.autoScrollOn : t.autoScrollOff} title={autoScroll ? t.autoScrollOn : t.autoScrollOff} onClick={() => setAutoScroll(prev => !prev)}>
          <ArrowDownToLine className="size-4" aria-hidden /><span className="hidden sm:inline">{autoScroll ? t.autoScrollOn : t.autoScrollOff}</span>
        </button>
        <button className={control} disabled={!logs.length} onClick={handleExport} aria-label={t.exportLogs} title={t.exportLogs}>
          <Download className="size-4" aria-hidden />.log
        </button>
        <button className={`${control} hover:text-bad-fg`} aria-label={t.clear} title={t.clear} onClick={handleClear} disabled={!logs.length}>
          <Trash2 className="size-4" aria-hidden /> <span className="hidden sm:inline">{t.clear}</span>
        </button>
      </div>
      {historyFailed && <p role="status" className="px-3 text-xs text-warn-fg">{t.logHistoryUnavailable}</p>}
      <div ref={containerRef} className="min-h-0 w-full flex-1 overflow-hidden bg-bg/40">
        {!visible.length ? (
          <p role="status" className="grid h-full place-items-center p-4 text-center text-[13px] text-muted">{logs.length ? t.noMatchingLogs : t.waitingLogs}</p>
        ) : (
          <FixedSizeList
            ref={listRef}
            height={height}
            width="100%"
            itemCount={visible.length}
            itemSize={28}
            onScroll={({ scrollOffset, scrollUpdateWasRequested }) => {
              if (!scrollUpdateWasRequested) {
                const totalHeight = visible.length * 28;
                const isAtBottom = scrollOffset >= totalHeight - height - 48;
                setAutoScroll(isAtBottom);
              }
            }}
          >
            {({ index, style }) => <LogLine style={style} entry={visible[index]} />}
          </FixedSizeList>
        )}
      </div>
    </div>
  );
}

export default LogTerminal;
