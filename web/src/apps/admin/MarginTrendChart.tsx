import { useState } from "react";
import { Panel } from "@/components/ui";
import { formatMicroAmount } from "@/lib/api";
import { cn } from "@/lib/cn";
import { useAdminText } from "./i18n";

interface DailyPoint {
  date: string;
  revenue_micro: number;
  cost_micro: number;
  requests: number;
}

const WIDTH = 600;
const HEIGHT = 180;

function pointAt(value: number, maxVal: number, idx: number, count: number): { x: number; y: number } {
  const x = count <= 1 ? WIDTH / 2 : 10 + idx * ((WIDTH - 20) / (count - 1));
  const y = HEIGHT - Math.round((value / maxVal) * (HEIGHT - 24)) - 12;
  return { x: Math.round(x), y };
}

function polyline(values: number[], maxVal: number): string {
  if (values.length === 0) return "";
  return values
    .map((v, idx) => pointAt(v, maxVal, idx, values.length))
    .map((p) => `${p.x},${p.y}`)
    .join(" ");
}

export function MarginTrendChart({
  daily,
  currency,
  days,
  hint,
}: {
  daily: DailyPoint[];
  currency: string;
  days: number;
  hint: string;
}) {
  const ta = useAdminText();
  const [activeIdx, setActiveIdx] = useState<number | null>(null);
  const maxDaily = Math.max(1, ...daily.map((d) => Math.max(d.revenue_micro, d.cost_micro)));
  const revPoints = polyline(daily.map((d) => d.revenue_micro), maxDaily);
  const costPoints = polyline(daily.map((d) => d.cost_micro), maxDaily);
  const active = activeIdx !== null && daily[activeIdx] ? daily[activeIdx] : null;
  const firstDate = daily[0]?.date.slice(5) ?? "";
  const midDate = daily[Math.floor(daily.length / 2)]?.date.slice(5) ?? "";
  const lastDate = daily[daily.length - 1]?.date.slice(5) ?? "";

  return (
    <Panel className="p-5">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h2 className="text-[16px] font-semibold text-primary">{ta("trendTitle")}</h2>
          <p className="mt-1 text-[14px] leading-5 text-secondary">
            {ta("trendSubtitle").replace("{days}", String(days))}
          </p>
        </div>
        <div className="flex items-center gap-4 text-[12px] text-secondary">
          <span className="inline-flex items-center gap-1.5">
            <span className="h-0.5 w-3 bg-accent" />
            {ta("trendDailyRevenue")}
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="h-0.5 w-3 bg-tertiary" />
            {ta("analyticsUpstreamCost")}
          </span>
        </div>
      </div>

      <div className="mt-4 w-full overflow-hidden rounded-control border border-hairline bg-canvas p-4">
        <svg
          viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
          role="img"
          aria-label={ta("trendAria")}
          className="h-44 w-full"
        >
          <line x1="0" y1="45" x2="600" y2="45" className="stroke-hairline" strokeWidth="1" />
          <line x1="0" y1="95" x2="600" y2="95" className="stroke-hairline" strokeWidth="1" />
          <line x1="0" y1="145" x2="600" y2="145" className="stroke-hairline" strokeWidth="1" />
          {revPoints ? <polyline fill="none" className="stroke-accent" strokeWidth="2" points={revPoints} /> : null}
          {costPoints ? <polyline fill="none" className="stroke-tertiary" strokeWidth="1.75" points={costPoints} /> : null}
          {daily.map((d, idx) => {
            const p = pointAt(d.revenue_micro, maxDaily, idx, daily.length);
            const isActive = activeIdx === idx;
            return (
              <circle
                key={d.date}
                cx={p.x}
                cy={p.y}
                r={isActive ? 5 : 3}
                tabIndex={0}
                role="button"
                aria-label={ta("trendInspect").replace("{date}", d.date)}
                className={cn(
                  "cursor-pointer outline-none",
                  isActive ? "fill-accent stroke-accent" : "fill-panel stroke-accent",
                )}
                strokeWidth="1.5"
                onMouseEnter={() => setActiveIdx(idx)}
                onFocus={() => setActiveIdx(idx)}
                onClick={() => setActiveIdx(idx)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    setActiveIdx(idx);
                  }
                }}
              />
            );
          })}
        </svg>
        <div className="mt-1 flex justify-between text-[12px] text-tertiary">
          <span>{firstDate}</span>
          <span>{midDate}</span>
          <span>{lastDate}</span>
        </div>
      </div>

      <div
        data-testid="margin-trend-readout"
        className="mt-3 flex min-h-9 flex-wrap items-center justify-between gap-2 rounded-control border border-hairline bg-panel px-3 py-2 text-[12px]"
      >
        {active ? (
          <>
            <span className="font-medium text-primary">{active.date}</span>
            <span className="text-secondary">
              {ta("trendReq").replace("{count}", active.requests.toLocaleString())}
            </span>
            <span className="text-accent">
              {ta("trendRev")} <span className="tabular-mono">{formatMicroAmount(active.revenue_micro, currency)}</span>
            </span>
            <span className="text-tertiary">
              {ta("trendCost")} <span className="tabular-mono">{formatMicroAmount(active.cost_micro, currency)}</span>
            </span>
          </>
        ) : (
          <span className="text-tertiary">{hint}</span>
        )}
      </div>
    </Panel>
  );
}
