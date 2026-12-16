import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

export interface MetricItem {
  label: string;
  value: ReactNode;
  meta?: ReactNode;
  tone?: "default" | "accent" | "healthy" | "warning" | "danger";
}

const VALUE_TONE = {
  default: "text-primary",
  accent: "text-accent",
  healthy: "text-healthy",
  warning: "text-warning",
  danger: "text-danger",
};

export function MetricStrip({
  items,
  compact = false,
  className,
}: {
  items: MetricItem[];
  compact?: boolean;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "grid grid-cols-2 divide-y divide-hairline overflow-hidden rounded-panel border border-hairline bg-panel sm:grid-cols-4 md:flex md:divide-x md:divide-y-0",
        className,
      )}
    >
      {items.map((item) => (
        <div
          key={item.label}
          className={cn(
            "min-w-0 flex-1",
            compact ? "px-3.5 py-2.5" : "px-4 py-3.5",
          )}
        >
          <div className="truncate text-[11px] font-medium text-secondary">
            {item.label}
          </div>
          <div
            className={cn(
              "mt-1 truncate tabular-mono font-medium",
              compact ? "text-[13px]" : "text-[20px] tracking-[-0.02em]",
              VALUE_TONE[item.tone ?? "default"],
            )}
          >
            {item.value}
          </div>
          {item.meta ? (
            <div className="mt-0.5 truncate tabular-mono text-[11px] text-tertiary">
              {item.meta}
            </div>
          ) : null}
        </div>
      ))}
    </div>
  );
}
