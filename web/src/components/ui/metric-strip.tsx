import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

export interface MetricItem {
  label: string;
  value: ReactNode;
  meta?: ReactNode;
  tone?: "default" | "accent" | "healthy" | "warning" | "danger";
  icon?: ReactNode;
  iconTone?: "accent" | "healthy" | "warning" | "danger" | "neutral";
}

const DOT_TONE: Record<NonNullable<MetricItem["tone"]>, string | undefined> = {
  default: undefined,
  accent: undefined,
  healthy: "bg-positive",
  warning: "bg-warning",
  danger: "bg-negative",
};

const ICON_TONE: Record<NonNullable<MetricItem["iconTone"]>, string> = {
  accent: "bg-primary-soft text-primary",
  healthy: "bg-positive-bg text-positive-fg",
  warning: "bg-warning-bg text-warning-fg",
  danger: "bg-negative-bg text-negative-fg",
  neutral: "bg-hover text-fg-2",
};

const GRID_CLASS = "grid [grid-template-columns:repeat(auto-fit,minmax(min(100%,168px),1fr))]";
const COMPACT_GRID_CLASS = "grid [grid-template-columns:repeat(auto-fit,minmax(min(100%,160px),1fr))]";

export function KpiCard({
  label,
  value,
  meta,
  icon,
  iconTone = "accent",
  tone = "default",
  surface = "tinted",
  className,
}: MetricItem & {
  surface?: "tinted" | "card";
  className?: string;
}) {
  const dotClass = !icon ? DOT_TONE[tone] : undefined;
  return (
    <div
      className={cn(
        "flex min-w-0 items-start gap-3.5 rounded-xl p-4",
        surface === "tinted"
          ? "bg-surface"
          : "border border-border bg-card",
        className,
      )}
    >
      {icon ? (
        <span
          aria-hidden="true"
          className={cn(
            "mt-0.5 inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-xl",
            ICON_TONE[iconTone],
          )}
        >
          {icon}
        </span>
      ) : null}
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-1.5 text-[13px] leading-5 text-fg-2" title={label}>
          {dotClass ? (
            <span aria-hidden="true" className={cn("h-1.5 w-1.5 shrink-0 rounded-full", dotClass)} />
          ) : null}
          <span className="truncate">{label}</span>
        </div>
        <div className="mt-1 truncate text-[24px] leading-[1.3] font-semibold text-fg tabular-nums">
          {value}
        </div>
        {meta ? (
          <div className="mt-1.5 truncate text-[12px] leading-4 text-fg-2 tabular-nums">
            {meta}
          </div>
        ) : null}
      </div>
    </div>
  );
}

export function MetricStrip({
  items,
  compact = false,
  framed = true,
  className,
}: {
  items: MetricItem[];
  compact?: boolean;
  framed?: boolean;
  className?: string;
}) {
  const gridClass = cn(compact ? COMPACT_GRID_CLASS : GRID_CLASS, compact ? "gap-3" : "gap-4");
  return (
    <div className={cn(gridClass, framed ? "rounded-xl border border-border bg-card" : "px-1", className)}>
      {items.map((item) => <KpiCard key={item.label} {...item} surface="tinted" className="bg-transparent" />)}
    </div>
  );
}
