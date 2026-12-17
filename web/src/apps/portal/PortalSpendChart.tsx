import { useState } from "react";
import { Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { formatMicroAmount } from "@/lib/api";
import type { PortalOverview } from "./types";

export function PortalSpendChart({
  daily,
  currency,
}: {
  daily: PortalOverview["daily_usage"];
  currency: string;
}) {
  const { t } = useI18n();
  const [selected, setSelected] = useState<number | null>(null);
  const count = daily.length;
  const fallbackIdx = count > 0 ? count - 1 : -1;
  const activeIdx =
    selected !== null && selected >= 0 && selected < count ? selected : fallbackIdx;
  const activeDay = activeIdx >= 0 ? daily[activeIdx] : null;
  const maxTotal = Math.max(
    1,
    ...daily.map((day) => day.llm_micro + day.multimodal_micro),
  );
  const plotLeft = 8;
  const plotTop = 8;
  const plotWidth = 544;
  const plotHeight = 118;
  const baselineY = plotTop + plotHeight;
  const slot = plotWidth / Math.max(1, count);
  const barWidth = Math.min(30, Math.max(10, slot - 14));
  const sevenDayTotal = daily.reduce(
    (sum, day) => sum + day.llm_micro + day.multimodal_micro,
    0,
  );

  return (
    <Panel className="flex flex-col justify-between p-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-[14px] font-medium text-primary">{t("portal.consumptionTitle")}</h2>
          <p className="mt-0.5 text-[12px] text-secondary">{t("portal.consumptionSubtitle")}</p>
        </div>
        <div className="text-right tabular-mono">
          <div className="font-medium text-primary">
            {formatMicroAmount(sevenDayTotal, currency)}
          </div>
          <div className="text-[11px] text-tertiary">{t("portal.chartTotal")}</div>
        </div>
      </div>

      <div className="mt-4">
        <svg
          data-testid="portal-spend-chart"
          viewBox="0 0 560 140"
          role="img"
          aria-label={t("portal.consumptionTitle")}
          className="h-40 w-full overflow-visible"
        >
          <line x1={plotLeft} y1={baselineY} x2={plotLeft + plotWidth} y2={baselineY} className="stroke-hairline" strokeWidth="1" />
          <line x1={plotLeft} y1={plotTop} x2={plotLeft + plotWidth} y2={plotTop} className="stroke-hairline" strokeWidth="1" strokeDasharray="3 4" />
          {daily.map((day, idx) => {
            const isActive = idx === activeIdx;
            const x = plotLeft + idx * slot;
            const barX = x + (slot - barWidth) / 2;
            const llmHeight = (day.llm_micro / maxTotal) * plotHeight;
            const multiHeight = (day.multimodal_micro / maxTotal) * plotHeight;
            const llmY = baselineY - llmHeight;
            const multiY = llmY - multiHeight;
            return (
              <g
                key={day.date}
                role="button"
                tabIndex={0}
                aria-label={`${day.date} · ${t("portal.chartLlm")} ${formatMicroAmount(day.llm_micro, currency)} · ${t("portal.chartMultimodal")} ${formatMicroAmount(day.multimodal_micro, currency)}`}
                onMouseEnter={() => setSelected(idx)}
                onFocus={() => setSelected(idx)}
                onClick={() => setSelected(idx)}
                className="cursor-pointer outline-none"
              >
                <rect
                  x={x}
                  y={plotTop}
                  width={slot}
                  height={plotHeight}
                  className={isActive ? "fill-elevated" : "fill-transparent"}
                />
                {day.llm_micro > 0 ? (
                  <rect x={barX} y={llmY} width={barWidth} height={Math.max(2, llmHeight)} rx="2" className="fill-accent" />
                ) : null}
                {day.multimodal_micro > 0 ? (
                  <rect x={barX} y={multiY} width={barWidth} height={Math.max(2, multiHeight)} rx="2" className="fill-tertiary" />
                ) : null}
              </g>
            );
          })}
        </svg>
        <div
          className="mt-1 grid gap-1 text-center text-[11px] tabular-mono"
          style={{ gridTemplateColumns: `repeat(${Math.max(1, count)}, minmax(0, 1fr))` }}
        >
          {daily.map((day, idx) => (
            <span key={day.date} className={idx === activeIdx ? "text-primary" : "text-tertiary"}>
              {day.date.slice(5)}
            </span>
          ))}
        </div>
      </div>

      <div
        data-testid="portal-spend-readout"
        className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 rounded-control border border-hairline bg-canvas px-3 py-2 text-[12px] tabular-mono"
      >
        <span className="text-tertiary">
          {t("portal.chartDate")}: <span className="text-primary">{activeDay?.date ?? "--"}</span>
        </span>
        <span className="inline-flex items-center gap-1.5 text-secondary">
          <span aria-hidden="true" className="h-2 w-2 rounded-full bg-accent" />
          <span>
            {t("portal.chartLlm")}: {formatMicroAmount(activeDay?.llm_micro ?? 0, currency)}
          </span>
        </span>
        <span className="inline-flex items-center gap-1.5 text-secondary">
          <span aria-hidden="true" className="h-2 w-2 rounded-full bg-tertiary" />
          <span>
            {t("portal.chartMultimodal")}: {formatMicroAmount(activeDay?.multimodal_micro ?? 0, currency)}
          </span>
        </span>
      </div>
    </Panel>
  );
}
