import { useReferenceMoney } from "@/lib/display-currency-context";
import { InteractiveTrendChart, type TrendSeries } from "@/components/charts";
import { Panel, PanelHeader } from "@/components/ui";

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
  const referenceMoney = useReferenceMoney();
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
    <Panel className="min-w-0">
      <PanelHeader
        title={ta("trendTitle")}
        subtitle={ta("trendSubtitle").replace("{days}", String(days))}
      />
      <div className="p-4 md:p-5">
        <InteractiveTrendChart
          labels={daily.map((d) => d.date.slice(5))}
          series={series}
          height={240}
          formatValue={(value) => referenceMoney(value, currency)}
          emptyMessage={ta("telemetryEmptyData")}
        />
        <p data-testid="margin-trend-readout" className="mt-3 text-[12px] leading-5 text-fg-2">
          {hint}
        </p>
      </div>
    </Panel>
  );
}
