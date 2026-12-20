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
    if (/\b(200|201|304)\b/.test(text)) return "text-emerald-400 font-medium";
    if (/\b(404|500|503)\b/i.test(text) || /error|failed|exception/i.test(text)) return "text-rose-500 font-bold";
    if (/warn|warning/i.test(text)) return "text-amber-400 font-medium";
    return "text-gray-300";
  };

  const copyLine = () => {
    navigator.clipboard?.writeText(entry.raw);
  };

  return (
    <div
      style={style}
      onClick={copyLine}
      title="Click to copy log line"
      className="flex gap-3 px-4 font-mono text-[11px] leading-6 overflow-x-auto text-ellipsis whitespace-pre hover:bg-gray-800/30 transition-colors border-b border-gray-900/10 cursor-pointer"
    >
      <span className="text-gray-600 select-none min-w-[50px] shrink-0">{entry.timestamp}</span>
      <span className={getLineColor(entry.raw)}>{entry.raw}</span>
    </div>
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
          setHeight(Math.max(150, entry.contentRect.height - 40));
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

  return (
    <div
      ref={containerRef}
      className="flex-1 w-full flex flex-col bg-gray-950 border border-gray-900 rounded-xl overflow-hidden"
    >
      <div className="flex justify-between items-center px-4 py-2 border-b border-gray-900 bg-gray-950/90 select-none">
        <span className="text-[10px] font-bold text-gray-500 uppercase tracking-wider font-mono">
          {t.terminalTitle}
        </span>
        <div className="flex gap-2">
          <button
            className={`text-[10px] font-medium font-mono px-2 py-0.5 rounded transition-all cursor-pointer ${
              autoScroll
                ? "bg-indigo-600/20 text-indigo-400 border border-indigo-500/30"
                : "bg-gray-800/30 text-gray-500 border border-gray-800"
            }`}
            onClick={() => setAutoScroll((prev) => !prev)}
          >
            {autoScroll ? t.autoScrollOn : t.autoScrollOff}
          </button>
          <button
            className="text-[10px] font-semibold font-mono px-2 py-0.5 rounded bg-gray-900 text-rose-400 hover:bg-rose-950/20 hover:text-rose-300 border border-gray-800 hover:border-rose-900/30 transition-all cursor-pointer"
            onClick={handleClear}
          >
            {t.clear}
          </button>
          <input
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t.searchLogs}
            aria-label={t.searchLogs}
            className="w-32 rounded border border-gray-800 bg-gray-900 px-2 py-0.5 font-mono text-[10px] text-gray-300 placeholder-gray-600 outline-none focus:border-indigo-600/50"
          />
          <button
            className="rounded border border-gray-800 bg-gray-900 px-2 py-0.5 font-mono text-[10px] font-semibold text-gray-400 transition-all hover:border-indigo-900/30 hover:text-indigo-300 cursor-pointer"
            onClick={handleExport}
            aria-label={t.exportLogs}
          >
            .log
          </button>
        </div>
      </div>

      <div className="flex-1 w-full bg-gray-950/40 p-1">
        {logs.length === 0 ? (
          <div className="h-full flex items-center justify-center text-xs text-gray-600 font-mono italic">
            {t.waitingLogs}
          </div>
        ) : visible.length === 0 ? (
          <div className="h-full flex items-center justify-center text-xs text-gray-600 font-mono italic">
            {t.noMatchingLogs}
          </div>
        ) : (
          <FixedSizeList
            ref={listRef}
            height={height}
            width="100%"
            itemCount={visible.length}
            itemSize={24}
            onScroll={({ scrollOffset, scrollUpdateWasRequested }) => {
              if (!scrollUpdateWasRequested) {
                const totalHeight = visible.length * 24;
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
