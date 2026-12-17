import { InteractiveTrendChart, type TrendSeries } from "@/components/charts";
import { Panel } from "@/components/ui";
import { formatMicroAmount } from "@/lib/api";
import { useAdminText } from "./i18n";

interface DailyPoint {
  date: string;
  revenue_micro: number;
  cost_micro: number;
  requests: number;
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
  const series: TrendSeries[] = [
    {
      key: "revenue",
      label: ta("trendDailyRevenue"),
      tone: "accent",
      values: daily.map((d) => d.revenue_micro),
    },
    {
      key: "cost",
      label: ta("analyticsUpstreamCost"),
      tone: "secondary",
      values: daily.map((d) => d.cost_micro),
    },
  ];

  return (
    <Panel className="p-5">
      <div>
        <h2 className="text-[16px] font-semibold text-primary">{ta("trendTitle")}</h2>
        <p className="mt-1 text-[14px] leading-5 text-secondary">
          {ta("trendSubtitle").replace("{days}", String(days))}
        </p>
      </div>
      <InteractiveTrendChart
        className="mt-4"
        labels={daily.map((d) => d.date.slice(5))}
        series={series}
        height={220}
        formatValue={(value) => formatMicroAmount(value, currency)}
        emptyMessage={ta("telemetryEmptyData")}
      />
      <p data-testid="margin-trend-readout" className="mt-3 text-[12px] text-tertiary">
        {hint}
      </p>
    </Panel>
  );
}
