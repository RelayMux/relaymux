import { Card, Statistic, Typography } from "@arco-design/web-react";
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
  healthy: "bg-arco-success-6",
  warning: "bg-arco-warning-6",
  danger: "bg-arco-danger-6",
};

const ICON_TONE: Record<NonNullable<MetricItem["iconTone"]>, string> = {
  accent: "bg-arco-primary-light-1 text-arco-primary-6",
  healthy: "bg-arco-success-light-1 text-arco-success-6",
  warning: "bg-arco-warning-light-1 text-arco-warning-6",
  danger: "bg-arco-danger-light-1 text-arco-danger-6",
  neutral: "bg-arco-fill-2 text-arco-text-2",
};

const GRID_CLASS = "grid [grid-template-columns:repeat(auto-fit,minmax(168px,1fr))]";
const COMPACT_GRID_CLASS = "grid [grid-template-columns:repeat(auto-fit,minmax(160px,1fr))]";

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
        "flex min-w-0 items-start gap-3.5 rounded-arco-large p-4",
        surface === "tinted"
          ? "bg-arco-fill-1"
          : "border border-arco-border-1 bg-arco-bg-2",
        className,
      )}
    >
      {icon ? (
        <span
          aria-hidden="true"
          className={cn(
            "mt-0.5 inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-arco-large",
            ICON_TONE[iconTone],
          )}
        >
          {icon}
        </span>
      ) : null}
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-1.5 text-[13px] leading-5 text-arco-text-3" title={label}>
          {dotClass ? (
            <span aria-hidden="true" className={cn("h-1.5 w-1.5 shrink-0 rounded-full", dotClass)} />
          ) : null}
          <span className="truncate">{label}</span>
        </div>
        <div className="mt-1 truncate text-[24px] leading-[1.3] font-semibold text-arco-text-1 tabular-nums">
          {value}
        </div>
        {meta ? (
          <div className="mt-1.5 truncate text-[12px] leading-4 text-arco-text-3 tabular-nums">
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
  const cells = items.map((item) => {
    const dotClass = DOT_TONE[item.tone ?? "default"];
    return (
      <div key={item.label} className="min-w-0 overflow-hidden">
        <Statistic
          className="w-full min-w-0 tabular-nums"
          title={
            <span className="flex min-w-0 items-center gap-1.5" title={item.label}>
              {dotClass ? (
                <span aria-hidden="true" className={cn("h-1.5 w-1.5 shrink-0 rounded-full", dotClass)} />
              ) : null}
              <span className="truncate">{item.label}</span>
            </span>
          }
          value={0}
          renderFormat={() => (
            <Typography.Text className="block truncate font-semibold text-arco-text-1">
              {item.value}
            </Typography.Text>
          )}
          extra={item.meta}
        />
      </div>
    );
  });

  if (framed) {
    return (
      <Card
        bordered={false}
        className={cn("overflow-hidden rounded-arco-large bg-arco-fill-1", className)}
      >
        <div className={gridClass}>{cells}</div>
      </Card>
    );
  }

  return <div className={cn(gridClass, "px-5 pt-3 pb-4", className)}>{cells}</div>;
}
