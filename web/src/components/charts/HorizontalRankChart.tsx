import type { ReactNode } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { TONE_BG, type ChartTone } from "./chart-tones";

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
          "rounded-panel border border-dashed border-hairline px-4 py-8 text-center text-[13px] text-tertiary",
          className,
        )}
      >
        {emptyMessage ?? t("charts.emptyData")}
      </div>
    );
  }

  const maxValue = Math.max(1, ...items.map((item) => Math.max(0, item.value)));
  const ranked = [...items].sort((left, right) => right.value - left.value);

  return (
    <div className={cn("flex flex-col gap-2", className)}>
      {ranked.map((item, index) => {
        const pct = Math.max(0, Math.min(100, (Math.max(0, item.value) / maxValue) * 100));
        const tone = item.tone ?? "accent";
        const rowClass = cn(
          "flex w-full flex-col gap-1.5 rounded-control border border-transparent px-2.5 py-2 text-left transition-colors",
          onSelect ? "cursor-pointer hover:border-hairline hover:bg-elevated" : undefined,
        );
        const body = (
          <>
            <div className="flex items-center justify-between gap-3">
              <div className="flex min-w-0 items-center gap-2">
                <span className="w-5 shrink-0 text-[12px] text-tertiary tabular-mono">{index + 1}</span>
                <span className="truncate text-[14px] font-medium text-primary">{item.label}</span>
                {item.secondaryLabel ? (
                  <span className="truncate text-[12px] text-tertiary">{item.secondaryLabel}</span>
                ) : null}
              </div>
              <span className="shrink-0 text-[13px] font-medium text-primary tabular-mono">{item.formattedValue}</span>
            </div>
            <div className="h-2 w-full overflow-hidden rounded-full bg-elevated">
              <div
                className={cn("h-full rounded-full transition-[width] duration-200", TONE_BG[tone])}
                style={{ width: `${pct}%` }}
              />
            </div>
            {item.meta ? (
              <div className="flex items-center justify-between gap-2 text-[12px] text-tertiary">{item.meta}</div>
            ) : null}
          </>
        );
        if (onSelect) {
          return (
            <button key={item.id} type="button" onClick={() => onSelect(item)} className={rowClass}>
              {body}
            </button>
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
