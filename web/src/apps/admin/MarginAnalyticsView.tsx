import { Download } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  DonutShareChart,
  HorizontalRankChart,
  type DonutSlice,
  type RankChartItem,
} from "@/components/charts";
import {
  Badge,
  Button,
  DataTable,
  MetricStrip,
  Panel,
  PanelHeader,
  SkeletonBar,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { apiRequest, formatMicroAmount } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import { MarginTrendChart } from "./MarginTrendChart";
import type { MarginAnalyticsResponse, MarginRouteAlert } from "./types";

interface SplitRow {
  label: string;
  amountMicro: number;
  pct: number;
}

function SplitPanel({
  title,
  rows,
  currency,
}: {
  title: string;
  rows: SplitRow[];
  currency: string;
}) {
  const ta = useAdminText();
  const slices: DonutSlice[] = rows
    .filter((row) => row.amountMicro > 0)
    .map((row, index) => ({
      id: row.label,
      label: row.label,
      value: row.amountMicro,
      tone: index === 0 ? "accent" : "secondary",
    }));
  return (
    <Panel className="min-w-0">
      <PanelHeader title={title} />
      <div className="p-4 md:p-5">
        <DonutShareChart
          slices={slices}
          formatValue={(value) => formatMicroAmount(value, currency)}
          emptyMessage={ta("telemetryEmptyData")}
        />
      </div>
    </Panel>
  );
}

function splitRows(
  aLabel: string,
  aValue: number,
  bLabel: string,
  bValue: number,
): SplitRow[] {
  const total = aValue + bValue;
  const pct = (v: number) => (total > 0 ? Math.round((v * 1000) / total) / 10 : 0);
  return [
    { label: aLabel, amountMicro: aValue, pct: pct(aValue) },
    { label: bLabel, amountMicro: bValue, pct: pct(bValue) },
  ];
}

export function MarginAnalyticsView({
  exportSignal,
  onExportHandled,
}: {
  exportSignal: number;
  onExportHandled?: () => void;
}) {
  const ta = useAdminText();
  const [days, setDays] = useState(30);
  const [data, setData] = useState<MarginAnalyticsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const handledSignal = useRef(0);

  const load = useCallback(async (d: number) => {
    setLoading(true);
    try {
      const res = await apiRequest<MarginAnalyticsResponse>(
        `/api/v1/admin/analytics/margin?days=${d}`,
      );
      setData(res);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load(days);
  }, [days, load]);

  const runExport = useCallback(() => {
    if (!data) return;
    const header =
      "provider,cost_mode,requests,revenue_micro,metered_cost_micro,monthly_fee_micro,total_cost_micro,unknown_cost_count,margin_bps,roi_bps,status\n";
    const body = (data.providers ?? [])
      .map(
        (r) =>
          `${r.provider_name},${r.cost_mode},${r.requests},${r.revenue_micro},${r.metered_cost_micro},${r.monthly_fee_micro},${r.total_cost_micro},${r.unknown_cost_count},${r.margin_bps},${r.roi_bps ?? ""},${r.status}`,
      )
      .join("\n");
    const blob = new Blob([header + body], { type: "text/csv;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `margin-analytics-${data.days}d.csv`;
    a.click();
    URL.revokeObjectURL(url);
  }, [data]);

  useEffect(() => {
    if (exportSignal === 0) {
      handledSignal.current = 0;
      return;
    }
    if (!data || handledSignal.current === exportSignal) return;
    handledSignal.current = exportSignal;
    runExport();
    onExportHandled?.();
  }, [exportSignal, data, runExport, onExportHandled]);

  const currency = data?.base_currency || "";
  const providers = data?.providers ?? [];
  const daily = data?.daily ?? [];
  const alerts = data?.alerts ?? [];

  const revenueRows = splitRows(
    ta("analyticsPayg"),
    data?.payg_revenue_micro ?? 0,
    ta("analyticsSub"),
    data?.subscription_revenue_micro ?? 0,
  );
  const costRows = splitRows(
    ta("analyticsMetered"),
    data?.metered_cost_micro ?? 0,
    ta("analyticsMonthly"),
    data?.monthly_contract_cost_micro ?? 0,
  );

  const costMixItems: RankChartItem[] = (data?.cost_mix ?? []).map((item) => ({
    id: item.label,
    label: item.label,
    value: item.cost_micro,
    formattedValue: formatMicroAmount(item.cost_micro, currency),
    meta: <span className="w-full text-right font-mono tabular-nums">{item.pct}%</span>,
  }));
  const cur = currency || ta("currencyBase");
  const settlementColumns: ColumnDef<MarginAnalyticsResponse["providers"][number]>[] = [
    { key: "provider", header: ta("providerLabel"), cell: (r) => <span className="font-medium text-arco-text-1">{r.provider_name}</span> },
    { key: "costMode", header: ta("analyticsColCostMode"), cell: (r) => <span className="text-arco-text-2">{adminEnumLabel(ta, r.cost_mode)}</span> },
    { key: "requests", header: ta("logsRequests"), mono: true, align: "right", cell: (r) => r.requests.toLocaleString() },
    { key: "revenue", header: `${ta("revenueLabel")} (${cur})`, mono: true, align: "right", cell: (r) => formatMicroAmount(r.revenue_micro, currency) },
    { key: "metered", header: ta("analyticsMetered"), mono: true, align: "right", cell: (r) => formatMicroAmount(r.metered_cost_micro, currency) },
    { key: "monthly", header: ta("analyticsMonthlyFee"), mono: true, align: "right", cell: (r) => formatMicroAmount(r.monthly_fee_micro, currency) },
    { key: "cost", header: `${ta("analyticsUpstreamCost")} (${cur})`, mono: true, align: "right", cell: (r) => formatMicroAmount(r.total_cost_micro, currency) },
    { key: "unknown", header: ta("analyticsColUnknown"), mono: true, align: "right", cell: (r) => String(r.unknown_cost_count) },
    {
      key: "margin",
      header: ta("analyticsColGrossMargin"),
      mono: true,
      align: "right",
      cell: (r) => (
        <span className={r.status === "watch" ? "text-arco-warning-6" : "text-arco-success-6"}>
          {(r.margin_bps / 100).toFixed(1)}%
        </span>
      ),
    },
    {
      key: "roi",
      header: ta("analyticsColSubRoi"),
      align: "right",
      cell: (r) => (
        <span className="text-arco-text-2">
          {r.roi_bps !== undefined ? ta("analyticsRoiValue").replace("{value}", (r.roi_bps / 10000).toFixed(2)) : "--"}
        </span>
      ),
    },
    {
      key: "status",
      header: ta("statusCol"),
      align: "right",
      cell: (r) => (
        <StatusDot
          tone={r.status === "healthy" ? "healthy" : "warning"}
          label={r.status === "healthy" ? ta("analyticsHealthy") : ta("analyticsWatch")}
        />
      ),
    },
  ];

  const alertColumns: ColumnDef<MarginRouteAlert>[] = [
    { key: "model", header: ta("modelLabel"), mono: true, cell: (r) => <span className="font-medium text-arco-text-1">{r.model_id}</span> },
    { key: "route", header: ta("routeIdLabel"), mono: true, cell: (r) => <span className="text-arco-text-2">{r.route_id}</span> },
    { key: "provider", header: ta("providerLabel"), cell: (r) => r.provider_name },
    { key: "status", header: ta("statusCol"), align: "right", cell: (r) => <Badge tone={r.status === "margin_inversion" ? "danger" : "warning"}>{adminEnumLabel(ta, r.status)}</Badge> },
    {
      key: "lossy",
      header: ta("lossyOverride"),
      align: "right",
      cell: (r) => <Badge tone={r.allow_lossy_failover ? "accent" : "neutral"}>{r.allow_lossy_failover ? ta("analyticsAllowed") : ta("analyticsBlocked")}</Badge>,
    },
  ];

  return (
    <div className="mx-auto w-full max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader
        section="analytics"
        actions={
          <Button variant="primary" disabled={!data} onClick={runExport}>
            <Download className="h-3.5 w-3.5" />
            <span>{ta("exportCsv")}</span>
          </Button>
        }
      />

      {loading && !data ? (
        <Panel className="p-5">
          <div className="space-y-3">
            <SkeletonBar className="h-6 w-1/3" />
            <SkeletonBar className="h-32 w-full" />
          </div>
        </Panel>
      ) : (
        <>
          <Panel className="min-w-0 p-4">
            <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
              <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1 text-[14px] text-arco-text-2">
                <span>
                  {ta("analyticsBaseCurrency")}{" "}
                  <span className="font-mono font-medium tabular-nums text-arco-text-1">
                    {currency || ta("analyticsUnconfigured")}
                  </span>
                </span>
                <span>
                  {ta("analyticsFloor")}{" "}
                  <span className="font-mono font-medium tabular-nums text-arco-text-1">
                    {((data?.margin_floor_bps ?? 0) / 100).toFixed(1)}%
                  </span>
                </span>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {[7, 30, 90].map((d) => (
                  <Button
                    key={d}
                    size="sm"
                    variant={days === d ? "primary" : "secondary"}
                    aria-pressed={days === d}
                    onClick={() => setDays(d)}
                  >
                    {ta("dayShort").replace("{d}", String(d))}
                  </Button>
                ))}
              </div>
            </div>
          </Panel>

          <Panel className="min-w-0">
            <PanelHeader title={ta("moduleOverview")} />
            <MetricStrip
              framed={false}
              items={[
                { label: ta("analyticsGrossRevenue"), value: formatMicroAmount(data?.gross_revenue_micro ?? 0, currency) },
                { label: ta("analyticsUpstreamCost"), value: formatMicroAmount(data?.upstream_cost_micro ?? 0, currency) },
                { label: ta("analyticsNetProfit"), value: formatMicroAmount(data?.net_profit_micro ?? 0, currency), tone: "accent" },
                { label: ta("analyticsBlendedMargin"), value: `${((data?.blended_margin_bps ?? 0) / 100).toFixed(1)}%`, tone: "healthy" },
                { label: ta("analyticsGuardBlocks"), value: String(data?.margin_guard_blocks ?? 0), tone: "warning" },
              ]}
            />
          </Panel>

          <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
            <SplitPanel title={ta("analyticsRevenueSplit")} rows={revenueRows} currency={currency} />
            <SplitPanel title={ta("analyticsCostSplit")} rows={costRows} currency={currency} />
          </div>

          <div className="grid grid-cols-1 gap-6 xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
            <MarginTrendChart daily={daily} currency={currency} days={days} hint={ta("analyticsSelectHint")} />

            <Panel className="min-w-0">
              <PanelHeader title={ta("analyticsCostMixTitle")} />
              <div className="space-y-5 p-4 md:p-5">
                <HorizontalRankChart
                  items={costMixItems}
                  emptyMessage={ta("analyticsCostMixEmpty")}
                />
                <div className="space-y-2 text-[14px] text-arco-text-2">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span>{ta("analyticsUnknownCostAttempts")}</span>
                    <span className="font-mono font-medium tabular-nums text-arco-text-1">
                      {data?.unknown_cost_attempts ?? 0}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span>{ta("analyticsMarginAlerts")}</span>
                    <span className="font-medium text-arco-text-1">
                      {ta("analyticsRoutesCount").replace("{count}", String(alerts.length))}
                    </span>
                  </div>
                </div>
              </div>
            </Panel>
          </div>

          <Panel className="min-w-0">
            <PanelHeader
              title={ta("analyticsAlerts")}
              action={
                <span className="text-[12px] text-arco-text-3">
                  {ta("analyticsRoutesCount").replace("{count}", String(alerts.length))}
                </span>
              }
            />
            <div className="overflow-x-auto p-4 md:p-5">
              <DataTable
                columns={alertColumns}
                rows={alerts}
                rowKey={(r) => r.route_id}
                emptyMessage={ta("dashNoAlerts")}
                framed={false}
              />
            </div>
          </Panel>

          <Panel className="min-w-0">
            <PanelHeader
              title={ta("analyticsProviderSettlement")}
              action={
                <span className="text-[12px] text-arco-text-3">
                  {ta("analyticsSettlementChannels").replace("{count}", String(providers.length))}
                </span>
              }
            />
            <div className="overflow-x-auto p-4 md:p-5">
              <DataTable
                columns={settlementColumns}
                rows={providers}
                rowKey={(r) => r.provider_id}
                emptyMessage={ta("analyticsSettlementEmpty")}
                framed={false}
              />
            </div>
          </Panel>
        </>
      )}
    </div>
  );
}
