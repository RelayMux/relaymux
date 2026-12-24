import { formatMicroAmount } from "@/lib/api";
import { useReferenceMoney, useDisplayCurrency } from "@/lib/display-currency-context";
import { Download, PiggyBank, Receipt, TrendingUp, Wallet } from "lucide-react";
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
  KpiCard,
  Panel,
  PanelHeader,
  SkeletonBar,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { apiRequest } from "@/lib/api";
import { cn } from "@/lib/cn";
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
  const referenceMoney = useReferenceMoney();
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
          formatValue={(value) => referenceMoney(value, currency)}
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
  const referenceMoney = useReferenceMoney();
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
      "currency,provider,cost_mode,requests,revenue_micro,metered_cost_micro,monthly_fee_micro,total_cost_micro,unknown_cost_count,margin_bps,roi_bps,status\n";
    const body = (data.providers ?? [])
      .map(
        (r) =>
          `${data.base_currency},${r.provider_name},${r.cost_mode},${r.requests},${r.revenue_micro},${r.metered_cost_micro},${r.monthly_fee_micro},${r.total_cost_micro},${r.unknown_cost_count},${r.margin_bps},${r.roi_bps ?? ""},${r.status}`,
      )
      .join("\n");
    const totals = (data.by_currency ?? []).map((row) =>
      [row.currency, row.revenue_micro, row.cost_micro, row.profit_micro, row.unknown_cost_count].join(","));
    const summary = ["currency,revenue_micro,cost_micro,profit_micro,unknown_cost_count", ...totals].join("\n");
    const blob = new Blob([summary + "\n\n" + header + body], { type: "text/csv;charset=utf-8" });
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
    formattedValue: referenceMoney(item.cost_micro, currency),
    meta: <span className="w-full text-right font-mono tabular-nums">{item.pct}%</span>,
  }));
  const { fx, selected } = useDisplayCurrency();
  const cur = (fx && selected) || currency || ta("currencyBase");
  const settlementColumns: ColumnDef<MarginAnalyticsResponse["providers"][number]>[] = [
    { key: "provider", header: ta("providerLabel"), cell: (r) => <span className="font-medium text-fg">{r.provider_name}</span> },
    { key: "costMode", header: ta("analyticsColCostMode"), cell: (r) => <span className="text-fg-2">{adminEnumLabel(ta, r.cost_mode)}</span> },
    { key: "requests", header: ta("logsRequests"), mono: true, align: "right", cell: (r) => r.requests.toLocaleString() },
    { key: "revenue", header: `${ta("revenueLabel")} (${cur})`, mono: true, align: "right", cell: (r) => referenceMoney(r.revenue_micro, currency) },
    { key: "metered", header: ta("analyticsMetered"), mono: true, align: "right", cell: (r) => referenceMoney(r.metered_cost_micro, currency) },
    { key: "monthly", header: ta("analyticsMonthlyFee"), mono: true, align: "right", cell: (r) => referenceMoney(r.monthly_fee_micro, currency) },
    { key: "cost", header: `${ta("analyticsUpstreamCost")} (${cur})`, mono: true, align: "right", cell: (r) => referenceMoney(r.total_cost_micro, currency) },
    { key: "unknown", header: ta("analyticsColUnknown"), mono: true, align: "right", cell: (r) => String(r.unknown_cost_count) },
    {
      key: "margin",
      header: ta("analyticsColGrossMargin"),
      mono: true,
      align: "right",
      cell: (r) => (
        <span className={r.status === "watch" ? "text-warning-fg" : "text-positive-fg"}>
          {(r.margin_bps / 100).toFixed(1)}%
        </span>
      ),
    },
    {
      key: "roi",
      header: ta("analyticsColSubRoi"),
      align: "right",
      cell: (r) => (
        <span className="text-fg-2">
          {r.roi_bps !== undefined ? ta("analyticsRoiValue").replace("{value}", (r.roi_bps / 10000).toFixed(2)) : "--"}
        </span>
      ),
    },
    {
      key: "status",
      header: ta("statusCol"),
      align: "right",
      cell: (r) => (
        <Badge tone={r.status === "margin_inversion" ? "danger" : "warning"}>
          <StatusDot tone={r.status === "margin_inversion" ? "danger" : "warning"} />
          {adminEnumLabel(ta, r.status)}
        </Badge>
      ),
    },
  ];

  const alertColumns: ColumnDef<MarginRouteAlert>[] = [
    { key: "model", header: ta("modelLabel"), cell: (r) => <span className="font-medium text-fg">{r.model_id}</span> },
    { key: "route", header: ta("routeIdLabel"), cell: (r) => <span className="text-fg-2">{r.route_id}</span> },
    { key: "provider", header: ta("providerLabel"), cell: (r) => r.provider_name },
    {
      key: "status",
      header: ta("statusCol"),
      align: "right",
      cell: (r) => (
        <StatusDot
          tone={r.status === "margin_inversion" ? "danger" : "warning"}
          label={adminEnumLabel(ta, r.status)}
        />
      ),
    },
    {
      key: "lossy",
      header: ta("lossyOverride"),
      align: "right",
      cell: (r) => <Badge tone={r.allow_lossy_failover ? "accent" : "neutral"}>{r.allow_lossy_failover ? ta("analyticsAllowed") : ta("analyticsBlocked")}</Badge>,
    },
  ];

  return (
    <div className="w-full min-w-0 space-y-6 px-6 pt-3 pb-6">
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
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
          {[0, 1, 2, 3].map((idx) => (
            <div key={idx} className="rounded-xl bg-surface p-4">
              <SkeletonBar className="h-4 w-1/2" />
              <SkeletonBar className="mt-3 h-7 w-2/3" />
            </div>
          ))}
        </div>
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1 text-[13px] text-fg-2">
              <span>
                {ta("analyticsBaseCurrency")}{" "}
                <span className="font-medium tabular-nums text-fg">
                  {currency || ta("analyticsUnconfigured")}
                </span>
              </span>
              <span>
                {ta("analyticsFloor")}{" "}
                <span className="font-medium tabular-nums text-fg">
                  {((data?.margin_floor_bps ?? 0) / 100).toFixed(1)}%
                </span>
              </span>
            </div>
            <div
              role="group"
              aria-label={ta("logsDays")}
              className="inline-flex h-8 items-center rounded-md bg-hover p-0.5"
            >
              {[7, 30, 90].map((d) => (
                <button
                  key={d}
                  type="button"
                  aria-pressed={days === d}
                  onClick={() => setDays(d)}
                  className={cn(
                    "h-7 cursor-pointer rounded-sm border-0 px-3 text-[12px] leading-none transition-colors focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-primary",
                    days === d
                      ? "bg-card font-medium text-fg"
                      : "bg-transparent text-fg-2 hover:text-fg",
                  )}
                >
                  {ta("dayShort").replace("{d}", String(d))}
                </button>
              ))}
            </div>
          </div>

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <KpiCard surface="card"
              icon={<Wallet className="h-4 w-4" />}
              iconTone="accent"
              label={ta("analyticsGrossRevenue")}
              value={referenceMoney(data?.gross_revenue_micro ?? 0, currency)}
            />
            <KpiCard surface="card"
              icon={<Receipt className="h-4 w-4" />}
              iconTone="neutral"
              label={ta("analyticsUpstreamCost")}
              value={referenceMoney(data?.upstream_cost_micro ?? 0, currency)}
            />
            <KpiCard surface="card"
              icon={<PiggyBank className="h-4 w-4" />}
              iconTone={(data?.net_profit_micro ?? 0) >= 0 ? "healthy" : "danger"}
              label={ta("analyticsNetProfit")}
              value={referenceMoney(data?.net_profit_micro ?? 0, currency)}
            />
            <KpiCard surface="card"
              icon={<TrendingUp className="h-4 w-4" />}
              iconTone={(data?.margin_guard_blocks ?? 0) > 0 ? "warning" : "healthy"}
              label={ta("analyticsBlendedMargin")}
              value={`${((data?.blended_margin_bps ?? 0) / 100).toFixed(1)}%`}
              meta={`${ta("analyticsGuardBlocks")}: ${data?.margin_guard_blocks ?? 0}`}
            />
          </div>

          <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
            {(data?.by_currency ?? []).filter((row) => row.currency !== currency).map((row) => (
              <div key={row.currency} className="col-span-full flex flex-wrap gap-4 tabular-mono">
                <span>{row.currency}</span>
                <span>{ta("revenueLabel")} {formatMicroAmount(row.revenue_micro, row.currency)}</span>
                <span>{ta("analyticsUpstreamCost")} {formatMicroAmount(row.cost_micro, row.currency)}</span>
                <span>{ta("analyticsNetProfit")} {formatMicroAmount(row.profit_micro, row.currency)}</span>
              </div>
            ))}
            <SplitPanel title={ta("analyticsRevenueSplit")} rows={revenueRows} currency={currency} />
            <SplitPanel title={ta("analyticsCostSplit")} rows={costRows} currency={currency} />
          </div>

          <div className="grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
            <MarginTrendChart daily={daily} currency={currency} days={days} hint={ta("analyticsSelectHint")} />

            <Panel className="min-w-0">
              <PanelHeader title={ta("analyticsCostMixTitle")} />
              <div className="space-y-5 p-4 md:p-5">
                <HorizontalRankChart
                  items={costMixItems}
                  emptyMessage={ta("analyticsCostMixEmpty")}
                />
                <div className="space-y-2 text-[14px] text-fg-2">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span>{ta("analyticsUnknownCostAttempts")}</span>
                    <span className="font-mono font-medium tabular-nums text-fg">
                      {data?.unknown_cost_attempts ?? 0}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span>{ta("analyticsMarginAlerts")}</span>
                    <span className="font-medium text-fg">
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
                <span className="text-[12px] text-fg-2">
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
                <span className="text-[12px] text-fg-2">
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
