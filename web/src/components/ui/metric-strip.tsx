import { Card, Statistic, Typography } from "@arco-design/web-react";
import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

export interface MetricItem {
  label: string;
  value: ReactNode;
  meta?: ReactNode;
  tone?: "default" | "accent" | "healthy" | "warning" | "danger";
}

const VALUE_TONE: Record<
  NonNullable<MetricItem["tone"]>,
  "primary" | "success" | "warning" | "error" | undefined
> = {
  default: undefined,
  accent: "primary",
  healthy: "success",
  warning: "warning",
  danger: "error",
};

const GRID_CLASS = "grid grid-cols-2 sm:grid-cols-4 md:flex";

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
  const gridClass = cn(GRID_CLASS, compact ? "gap-3" : "gap-4");
  const cells = items.map((item) => {
    const tone = VALUE_TONE[item.tone ?? "default"];
    return (
      <div key={item.label} className="min-w-0 md:flex-1">
        <Statistic
          className="w-full min-w-0 tabular-nums"
          title={item.label}
          value={0}
          renderFormat={() =>
            tone ? (
              <Typography.Text type={tone}>{item.value}</Typography.Text>
            ) : (
              item.value
            )
          }
          extra={item.meta}
        />
      </div>
    );
  });

  if (framed) {
    return (
      <Card className={cn("overflow-hidden", className)}>
        <div className={gridClass}>{cells}</div>
      </Card>
    );
  }

  return <div className={cn(gridClass, "p-4", className)}>{cells}</div>;
}
