import { InteractiveTrendChart, type TrendSeries } from "@/components/charts";
import { Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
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
  const tx = useSurfaceText();
  const labels = daily.map((day) => day.date.slice(5));
  const series: TrendSeries[] = [
    {
      key: "llm",
      label: t("portal.chartLlm"),
      tone: "accent",
      values: daily.map((day) => day.llm_micro),
    },
    {
      key: "multimodal",
      label: t("portal.chartMultimodal"),
      tone: "secondary",
      values: daily.map((day) => day.multimodal_micro),
    },
  ];
  const llmTotal = daily.reduce((sum, day) => sum + day.llm_micro, 0);
  const multimodalTotal = daily.reduce((sum, day) => sum + day.multimodal_micro, 0);
  const sevenDayTotal = llmTotal + multimodalTotal;
  const dateRange =
    daily.length > 0 ? `${daily[0].date} – ${daily[daily.length - 1].date}` : "--";

  return (
    <Panel className="flex min-w-0 flex-col justify-between gap-4 p-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="text-[16px] font-semibold text-primary">{t("portal.consumptionTitle")}</h2>
          <p className="mt-1 text-[14px] text-secondary">{t("portal.consumptionSubtitle")}</p>
        </div>
        <div className="text-right">
          <div className="text-[16px] font-semibold text-primary tabular-mono">
            {formatMicroAmount(sevenDayTotal, currency)}
          </div>
          <div className="text-[12px] text-tertiary">{t("portal.chartTotal")}</div>
        </div>
      </div>

      <div data-testid="portal-spend-chart" className="mt-2 min-w-0">
        <InteractiveTrendChart
          series={series}
          labels={labels}
          formatValue={(value) => formatMicroAmount(value, currency)}
          defaultMode="stacked"
          modeLabels={{
            line: tx("surface.chartModeLine"),
            bar: tx("surface.chartModeBar"),
            stacked: tx("surface.chartModeStacked"),
          }}
          emptyMessage={tx("surface.chartEmpty")}
        />
      </div>

      <div
        data-testid="portal-spend-readout"
        className="flex flex-wrap items-center gap-x-4 gap-y-1 rounded-control border border-hairline bg-canvas px-3 py-2 text-[12px]"
      >
        <span className="text-tertiary">
          {t("portal.chartDate")}: <span className="text-primary">{dateRange}</span>
        </span>
        <span className="inline-flex items-center gap-1.5 text-secondary">
          <span aria-hidden="true" className="h-2 w-2 rounded-full bg-accent" />
          <span>
            {t("portal.chartLlm")}:{" "}
            <span className="tabular-mono text-primary">{formatMicroAmount(llmTotal, currency)}</span>
          </span>
        </span>
        <span className="inline-flex items-center gap-1.5 text-secondary">
          <span aria-hidden="true" className="h-2 w-2 rounded-full bg-secondary" />
          <span>
            {t("portal.chartMultimodal")}:{" "}
            <span className="tabular-mono text-primary">{formatMicroAmount(multimodalTotal, currency)}</span>
          </span>
        </span>
      </div>
    </Panel>
  );
}
