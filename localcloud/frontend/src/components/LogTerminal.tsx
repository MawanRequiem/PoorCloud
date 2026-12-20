import { ArrowDownToLine, Download, Search, Terminal, Trash2 } from "lucide-react";
import React, { useState, useEffect, useRef } from "react";
import { FixedSizeList } from "react-window";
import { EventsOn } from "../../wailsjs/runtime/runtime";
import { GetProjectLogs } from "../../wailsjs/go/main/App";
import { useT } from "../i18n";

interface LogEntry {
  raw: string;
  timestamp: string;
  seq?: number;
}

export const mergeLogs = (history:LogEntry[],live:LogEntry[]):LogEntry[] => {
 const seen=new Set<number>();return [...history,...live].filter(entry=>{if(entry.seq===undefined)return true;if(seen.has(entry.seq))return false;seen.add(entry.seq);return true}).sort((a,b)=>(a.seq??Number.MAX_SAFE_INTEGER)-(b.seq??Number.MAX_SAFE_INTEGER)).slice(-1000);
};

const parseLogLine = (line: string): LogEntry => {
  const now = new Date();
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
    navigator.clipboard?.writeText(entry.raw);
  };

  return (
    <button type="button"
      style={style}
      onClick={copyLine}
      title="Click to copy log line"
      className="flex gap-4 px-4 text-left font-mono text-xs leading-7 overflow-x-auto whitespace-pre hover:bg-raised transition-colors cursor-pointer focus-visible:-outline-offset-2"
    >
      <span className="text-muted tabular-nums select-none min-w-[60px] shrink-0">{entry.timestamp}</span>
      <span className={getLineColor(entry.raw)}>{entry.raw}</span>
    </button>
  );
};

interface LogTerminalProps {
  projectID?: string;
}

export const LogTerminal: React.FC<LogTerminalProps> = ({ projectID }) => {
  const t = useT();
  const [logs, setLogs] = useState<LogEntry[]>([]);
  const [query, setQuery] = useState("");
  const listRef = useRef<FixedSizeList>(null);
  const [autoScroll, setAutoScroll] = useState(true);
  const containerRef = useRef<HTMLDivElement>(null);
  const [height, setHeight] = useState(250);

  useEffect(() => {
    if (containerRef.current) {
      const resizeObserver = new ResizeObserver((entries) => {
        for (let entry of entries) {
          setHeight(Math.max(1, entry.contentRect.height));
        }
      });
      resizeObserver.observe(containerRef.current);
      return () => resizeObserver.disconnect();
    }
  }, []);

  useEffect(() => {
    let cancelled = false;
    setLogs([]);
    if (projectID) {
      GetProjectLogs(projectID)
        .then((entries) => {
          if (cancelled) return;
          if (entries && entries.length > 0) {
            const mapped: LogEntry[] = entries.map((e) => {
              const d = new Date(e.timestamp);
              const timeStr = d.toLocaleTimeString([], {
                hour: "2-digit",
                minute: "2-digit",
                second: "2-digit",
                hour12: false,
              });
              return { raw: e.text, timestamp: timeStr, seq: e.seq };
            });
            setLogs(previous => mergeLogs(mapped,previous));
          } else {
            // Preserve live records received while history was loading.
          }
        })
        .catch(() => {
          // Live logging remains usable if history cannot be loaded.
        });
    } else {
      setLogs([]);
    }

    const unsubscribe = EventsOn("process-log", (data: { projectID: string; lines: string[]; entries?: {text:string;seq:number;timestamp:number}[] }) => {
      if (projectID && data.projectID !== projectID) return;
      setLogs((prev) => {
        const incoming = data.entries?.map(e => ({...parseLogLine(e.text),seq:e.seq})) ?? (data.lines || []).map(parseLogLine);
        return mergeLogs(prev,incoming);
      });
    });

    return () => {
      cancelled = true;
      unsubscribe();
    };
  }, [projectID]);

  useEffect(() => {
    if (autoScroll && listRef.current && visible.length > 0) {
      listRef.current.scrollToItem(visible.length - 1, "end");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [logs, autoScroll, query]);

  const handleClear = () => setLogs([]);

  const handleExport = () => {
    if (logs.length === 0) return;
    const body = logs.map((l) => `[${l.timestamp}] ${l.raw}`).join("\n");
    const blob = new Blob([body], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `localcloud-${projectID || "logs"}-${new Date().toISOString().slice(0, 10)}.log`;
    a.click();
    URL.revokeObjectURL(url);
  };

  // Search filters what is rendered; the buffer itself stays intact.
  const visible = query.trim()
    ? logs.filter((l) => l.raw.toLowerCase().includes(query.trim().toLowerCase()))
    : logs;

  const control = "inline-flex h-10 items-center gap-2 rounded-lg border border-line bg-raised px-3 text-[13px] font-medium transition-colors hover:border-line-strong disabled:opacity-50";
  return (
    <div className="flex min-h-0 w-full flex-1 flex-col overflow-hidden rounded-2xl border border-line bg-surface">
      <div className="flex flex-wrap items-center gap-2 border-b border-line p-3">
        <h2 className="mr-2 flex items-center gap-2 text-sm font-semibold">
          <Terminal className="size-4 text-muted" aria-hidden /> {t.terminalTitle}
          <span className="font-mono text-xs font-normal tabular-nums text-muted">{visible.length}{query.trim() && ` / ${logs.length}`}</span>
        </h2>
        <div className="relative min-w-0 flex-1 basis-36">
          <Search className="pointer-events-none absolute left-3 top-3 size-4 text-muted" aria-hidden />
          <input type="search" value={query} onChange={e => setQuery(e.target.value)} placeholder={t.searchLogs} aria-label={t.searchLogs}
            className="h-10 w-full rounded-lg border border-line bg-bg pl-9 pr-2 text-[13px] text-fg placeholder:text-muted focus:border-accent" />
        </div>
        <button className={`${control} aria-pressed:border-accent/40 aria-pressed:text-accent`} aria-pressed={autoScroll} onClick={() => setAutoScroll(prev => !prev)}>
          <ArrowDownToLine className="size-4" aria-hidden />{autoScroll ? t.autoScrollOn : t.autoScrollOff}
        </button>
        <button className={control} disabled={!logs.length} onClick={handleExport} aria-label={t.exportLogs} title={t.exportLogs}>
          <Download className="size-4" aria-hidden />.log
        </button>
        <button className={`${control} hover:text-bad-fg`} onClick={handleClear} disabled={!logs.length}>
          <Trash2 className="size-4" aria-hidden />{t.clear}
        </button>
      </div>
      <div ref={containerRef} className="min-h-0 w-full flex-1 bg-bg/40 py-2">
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
};

export default LogTerminal;
