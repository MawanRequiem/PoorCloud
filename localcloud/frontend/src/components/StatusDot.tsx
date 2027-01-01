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
    dot: "bg-ok",
    ring: "border-ok/40 motion-safe:animate-[ping_800ms_ease-out_1]",
    text: "text-ok-fg",
  },
  CONNECTING: {
    dot: "bg-warn",
    ring: "border-warn/40 motion-safe:animate-[ping_1.5s_ease-out_infinite]",
    text: "text-warn-fg",
  },
  RECONNECTING: {
    dot: "bg-warn",
    ring: "border-warn/40 motion-safe:animate-[ping_1.5s_ease-out_infinite]",
    text: "text-warn-fg",
  },
  FAILED: {
    dot: "bg-bad",
    ring: "border-bad/40",
    text: "text-bad-fg",
  },
};

export const StatusDot: React.FC<StatusDotProps> = ({ status, label, showLabel = true }) => {
  // Color-only status fails WCAG; the label carries the meaning.
  const styles =
    COLORS[status] ?? {
      dot: "bg-faint",
      ring: "",
      text: "text-muted",
    };
  const text = label ?? status;

  return (
    <div className="flex items-center gap-2">
      <span
        role="img"
        aria-label={text}
        title={text}
        className="relative flex size-2 shrink-0"
      >
        <span
          key={status}
          className={`absolute inline-flex h-full w-full rounded-full border-2 ${styles.ring}`}
        />
        <span
          className={`relative inline-flex rounded-full size-2 ${styles.dot}`}
        />
      </span>
      {showLabel && (
        <span
          className={`text-xs font-medium ${styles.text}`}
        >
          {text}
        </span>
      )}
    </div>
  );
};

export default StatusDot;
