import React, { useState, useEffect, useRef } from "react";
import { FixedSizeList } from "react-window";
import { EventsOn } from "../../wailsjs/runtime/runtime";
import { useT } from "../i18n";

interface LogEntry {
  raw: string;
  timestamp: string;
}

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

  return (
    <div
      style={style}
      className="flex gap-3 px-4 font-mono text-[11px] leading-6 overflow-hidden text-ellipsis whitespace-nowrap hover:bg-gray-800/30 transition-colors border-b border-gray-900/10"
    >
      <span className="text-gray-600 select-none min-w-[50px]">{entry.timestamp}</span>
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
    setLogs([]);
    const unsubscribe = EventsOn("process-log", (data: { projectID: string; lines: string[] }) => {
      if (projectID && data.projectID !== projectID) return;
      setLogs((prev) => {
        const newLogs = [...prev, ...(data.lines || []).map((line) => parseLogLine(line))];
        return newLogs.slice(-1000);
      });
    });

    return () => unsubscribe();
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
      className="flex-1 w-full flex flex-col bg-gray-950/80 border border-gray-900 rounded-xl overflow-hidden shadow-inner"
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
            {visible.length === 0 && logs.length > 0 ? "∅" : t.waitingLogs}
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
