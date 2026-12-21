import React, { useState, useEffect } from "react";
import {
  AreaChart,
  Area,
  ReferenceLine,
  XAxis,
  YAxis,
  Tooltip,
  ResponsiveContainer,
} from "recharts";
import { EventsOn } from "../../wailsjs/runtime/runtime";

interface DataPoint {
  time: string;
  value: number;
}

interface ResourceChartProps {
  type: "ram" | "cpu";
  limit: number;
  projectID?: string;
  title: string;
  limitLabel: string;
}

interface ResourceEvent {
  projectID: string;
  ramMB: number;
  ramPercent: number;
  cpuPercent: number;
  timestamp: number;
}

export const ResourceChart: React.FC<ResourceChartProps> = ({ type, limit, projectID, title, limitLabel }) => {
  const [data, setData] = useState<DataPoint[]>([]);

  useEffect(() => {
    setData([]);
    const unsubscribe = EventsOn("resource-usage", (usage: ResourceEvent) => {
      if (projectID && usage.projectID !== projectID) return;

      setData((prev) => {
        const dateObj = new Date(usage.timestamp);
        const timeStr = dateObj.toLocaleTimeString([], {
          hour: "2-digit",
          minute: "2-digit",
          second: "2-digit",
          hour12: false,
        });

        const point = {
          time: timeStr,
          value: type === "ram" ? usage.ramMB : usage.cpuPercent,
        };

        return [...prev, point].slice(-60);
      });
    });

    return () => unsubscribe();
  }, [type, projectID]);

  const isRAM = type === "ram";
  const latest = data.length > 0 ? data[data.length - 1].value.toFixed(1) : "—";

  return (
    <div
      className="flex-1 min-w-0 bg-surface border border-line rounded-2xl p-4 flex flex-col"
      role="img"
      aria-label={`${title}: ${latest} ${isRAM ? "MB" : "%"}, ${limitLabel}`}
    >
      <div className="flex flex-wrap gap-2 justify-between items-baseline mb-2">
        <h3 className="text-sm font-medium text-muted">
          {title}
        </h3>
        <span className="text-lg font-semibold text-fg tabular-nums">
          {latest} {isRAM ? "MB" : "%"}
        </span>
      </div>

      <div className="h-[140px] w-full select-none">
        <ResponsiveContainer width="100%" height="100%">
          <AreaChart
            data={data}
            margin={{ top: 20, right: 10, left: -12, bottom: 0 }}
          >
            <XAxis
              dataKey="time"
              tickLine={false}
              axisLine={false}
              tick={{ fontSize: 11, fill: "var(--faint)", fontFamily: "monospace" }}
            />
            <YAxis
              tickLine={false}
              axisLine={false}
              domain={[0, (dataMax: number) => Math.max(limit * 1.2, dataMax, 10)]}
              tick={{ fontSize: 11, fill: "var(--faint)", fontFamily: "monospace" }}
            />
            <Tooltip
              contentStyle={{
                backgroundColor: "var(--raised)",
                border: "1px solid var(--line)",
                borderRadius: "8px",
                fontSize: "11px",
                fontFamily: "monospace",
                color: "var(--fg)",
              }}
              labelStyle={{ color: "var(--muted)" }}
            />

            <Area
              type="monotone"
              dataKey="value"
              stroke="var(--accent)"
              strokeWidth={2}
              fill="var(--accent)" fillOpacity={0.1}
              isAnimationActive={false}
            />

            {limit > 0 && (
              <ReferenceLine
                y={limit}
                stroke="var(--bad-fg)"
                strokeWidth={1.5}
                strokeDasharray="4 4"
                label={{
                  value: limitLabel,
                  fill: "var(--bad-fg)",
                  fontSize: 11,
                  position: "top",
                  fontFamily: "monospace",
                }}
              />
            )}
          </AreaChart>
        </ResponsiveContainer>
      </div>
    </div>
  );
};

export default ResourceChart;
