import type { CSSProperties, ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Progress } from "@/components/ui/progress";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { chartToneColor, type ChartTone } from "./chart-tones";

export interface RankChartItem {
  id: string;
  label: string;
  secondaryLabel?: string;
  value: number;
  formattedValue: string;
  meta?: ReactNode;
  tone?: ChartTone;
}

export interface HorizontalRankChartProps {
  items: RankChartItem[];
  onSelect?: (item: RankChartItem) => void;
  emptyMessage?: string;
  className?: string;
}

// Layout only: let the stock Arco ghost button stretch over multi-line row content.
const ROW_BUTTON_LAYOUT: CSSProperties = {
  width: "100%",
  height: "auto",
  padding: "6px 10px",
  flexDirection: "column",
  alignItems: "stretch",
  justifyContent: "flex-start",
  whiteSpace: "normal",
  textAlign: "left",
};

function sortableValue(value: number): number {
  return typeof value === "number" && Number.isFinite(value)
    ? value
    : Number.NEGATIVE_INFINITY;
}

export function HorizontalRankChart({
  items,
  onSelect,
  emptyMessage,
  className,
}: HorizontalRankChartProps) {
  const { t } = useI18n();
  if (items.length === 0) {
    return (
      <div
        className={cn(
          "rounded-arco-medium border border-dashed border-arco-border-2 bg-arco-fill-1 px-4 py-8 text-center text-[13px] text-arco-text-3",
          className,
        )}
      >
        {emptyMessage ?? t("charts.emptyData")}
      </div>
    );
  }

  const maxValue = Math.max(
    1,
    ...items.map((item) =>
      Number.isFinite(item.value) ? Math.max(0, item.value) : 0,
    ),
  );
  const ranked = [...items].sort(
    (left, right) => sortableValue(right.value) - sortableValue(left.value),
  );

  return (
    <div className={cn("flex flex-col gap-1", className)}>
      {ranked.map((item, index) => {
        const safeValue = Number.isFinite(item.value)
          ? Math.max(0, item.value)
          : 0;
        const pct = Math.max(0, Math.min(100, (safeValue / maxValue) * 100));
        const tone = item.tone ?? "accent";
        const rowClass = "block w-full px-2.5 py-1.5 text-left";
        const body = (
          <span className="flex w-full min-w-0 flex-col gap-1.5 text-left">
            <span className="flex items-center justify-between gap-3">
              <span className="flex min-w-0 items-center gap-2">
                <span className="w-5 shrink-0 font-mono text-[12px] tabular-nums text-arco-text-3">
                  {index + 1}
                </span>
                <span className="truncate text-[14px] font-medium text-arco-text-1">
                  {item.label}
                </span>
                {item.secondaryLabel ? (
                  <span className="truncate text-[12px] text-arco-text-3">
                    {item.secondaryLabel}
                  </span>
                ) : null}
              </span>
              <span className="shrink-0 font-mono text-[13px] font-medium tabular-nums text-arco-text-1">
                {item.formattedValue}
              </span>
            </span>
            <span className="block w-full">
              <Progress
                percent={pct}
                showText={false}
                size="small"
                color={chartToneColor(tone)}
              />
            </span>
            {item.meta ? (
              <span className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 text-[12px] text-arco-text-3">
                {item.meta}
              </span>
            ) : null}
          </span>
        );
        if (onSelect) {
          return (
            <Button
              key={item.id}
              size="sm"
              variant="ghost"
              onClick={() => onSelect(item)}
              style={ROW_BUTTON_LAYOUT}
            >
              {body}
            </Button>
          );
        }
        return (
          <div key={item.id} className={rowClass}>
            {body}
          </div>
        );
      })}
    </div>
  );
}
