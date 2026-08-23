import React from "react";

interface StatusDotProps {
  status: string;
  /** Optional label override; defaults to the raw status string. */
  label?: string;
  /** Hide the text (compact spots like the collapsed sidebar). */
  showLabel?: boolean;
}

const COLORS: Record<string, { dot: string; ring: string; text: string }> = {
  CONNECTED: {
    dot: "bg-emerald-500",
    ring: "border-emerald-500/30 animate-ping",
    text: "text-emerald-400",
  },
  CONNECTING: {
    dot: "bg-amber-500 animate-pulse",
    ring: "border-amber-500/30 animate-ping",
    text: "text-amber-400",
  },
  RECONNECTING: {
    dot: "bg-amber-500 animate-pulse",
    ring: "border-amber-500/30 animate-ping",
    text: "text-amber-400",
  },
  FAILED: {
    dot: "bg-red-500",
    ring: "border-red-500/30 animate-ping",
    text: "text-red-400",
  },
};

export const StatusDot: React.FC<StatusDotProps> = ({ status, label, showLabel = true }) => {
  // Color-only status fails WCAG; the label carries the meaning.
  const styles =
    COLORS[status] ?? {
      dot: "bg-gray-600",
      ring: "",
      text: "text-gray-400",
    };
  const text = label ?? status;

  return (
    <div className="flex items-center gap-2" id="status-dot-container">
      <span
        role="img"
        aria-label={text}
        title={text}
        className="relative flex h-2.5 w-2.5"
      >
        <span
          className={`absolute inline-flex h-full w-full rounded-full border-2 ${styles.ring}`}
        />
        <span
          className={`relative inline-flex rounded-full h-2.5 w-2.5 ${styles.dot}`}
        />
      </span>
      {showLabel && (
        <span
          className={`font-mono text-xs font-semibold uppercase tracking-wider ${styles.text}`}
        >
          {text}
        </span>
      )}
    </div>
  );
};

export default StatusDot;
