import { useCallback, useEffect, useState } from "react";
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
  return (
    <Panel className="p-5">
      <h2 className="text-[16px] font-semibold text-primary">{title}</h2>
      <div className="mt-3 space-y-3">
        {rows.map((row) => (
          <div key={row.label}>
            <div className="flex items-center justify-between gap-2 text-[12px]">
              <span className="text-secondary">{row.label}</span>
              <span className="text-primary tabular-mono">
                {formatMicroAmount(row.amountMicro, currency)}{" "}
                <span className="text-tertiary">· {row.pct.toFixed(1)}%</span>
              </span>
            </div>
            <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-elevated">
              <div className="h-full bg-accent" style={{ width: `${Math.min(100, row.pct)}%` }} />
            </div>
          </div>
        ))}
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

export function MarginAnalyticsView({ exportSignal }: { exportSignal: number }) {
  const ta = useAdminText();
  const [days, setDays] = useState(30);
  const [data, setData] = useState<MarginAnalyticsResponse | null>(null);
  const [loading, setLoading] = useState(true);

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

  useEffect(() => {
    if (exportSignal <= 0 || !data) return;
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
  }, [exportSignal, data]);

  if (loading && !data) {
    return (
      <div className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
        <AdminPageHeader section="analytics" />
        <Panel className="space-y-3 p-5">
          <SkeletonBar className="h-6 w-1/3" />
          <SkeletonBar className="h-32 w-full" />
        </Panel>
      </div>
    );
  }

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

  const cur = currency || ta("currencyBase");
  const settlementColumns: ColumnDef<MarginAnalyticsResponse["providers"][number]>[] = [
    { key: "provider", header: ta("providerLabel"), cell: (r) => <span className="font-medium text-primary">{r.provider_name}</span> },
    { key: "costMode", header: ta("analyticsColCostMode"), cell: (r) => <span className="text-secondary">{adminEnumLabel(ta, r.cost_mode)}</span> },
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
        <span className={r.status === "watch" ? "text-warning" : "text-healthy"}>
          {(r.margin_bps / 100).toFixed(1)}%
        </span>
      ),
    },
    {
      key: "roi",
      header: ta("analyticsColSubRoi"),
      align: "right",
      cell: (r) => (
        <span className="text-secondary">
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
          className="text-secondary"
        />
      ),
    },
  ];

  const alertColumns: ColumnDef<MarginRouteAlert>[] = [
    { key: "model", header: ta("modelLabel"), mono: true, cell: (r) => <span className="font-medium text-primary">{r.model_id}</span> },
    { key: "route", header: ta("routeIdLabel"), mono: true, cell: (r) => <span className="text-secondary">{r.route_id}</span> },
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
    <div className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader section="analytics" />
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-[14px] text-secondary">
          {ta("analyticsBaseCurrency")} <span className="font-medium text-primary tabular-mono">{currency || ta("analyticsUnconfigured")}</span>
          {" · "}{ta("analyticsFloor")} <span className="tabular-mono">{((data?.margin_floor_bps ?? 0) / 100).toFixed(1)}%</span>
        </span>
        <div className="flex items-center gap-1.5">
          {[7, 30, 90].map((d) => (
            <Button key={d} size="sm" variant={days === d ? "primary" : "secondary"} onClick={() => setDays(d)}>
              {ta("dayShort").replace("{d}", String(d))}
            </Button>
          ))}
        </div>
      </div>

      <MetricStrip
        items={[
          { label: ta("analyticsGrossRevenue"), value: formatMicroAmount(data?.gross_revenue_micro ?? 0, currency) },
          { label: ta("analyticsUpstreamCost"), value: formatMicroAmount(data?.upstream_cost_micro ?? 0, currency) },
          { label: ta("analyticsNetProfit"), value: formatMicroAmount(data?.net_profit_micro ?? 0, currency), tone: "accent" },
          { label: ta("analyticsBlendedMargin"), value: `${((data?.blended_margin_bps ?? 0) / 100).toFixed(1)}%`, tone: "healthy" },
          { label: ta("analyticsGuardBlocks"), value: String(data?.margin_guard_blocks ?? 0), tone: "warning" },
        ]}
      />

      <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
        <SplitPanel title={ta("analyticsRevenueSplit")} rows={revenueRows} currency={currency} />
        <SplitPanel title={ta("analyticsCostSplit")} rows={costRows} currency={currency} />
      </div>

      <div className="grid grid-cols-1 gap-6 xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
        <MarginTrendChart daily={daily} currency={currency} days={days} hint={ta("analyticsSelectHint")} />

        <Panel className="flex flex-col justify-between gap-6 p-5">
          <div>
            <h2 className="text-[16px] font-semibold text-primary">{ta("analyticsCostMixTitle")}</h2>
            <div className="mt-4 space-y-3">
              {(data?.cost_mix ?? []).length === 0 ? (
                <div className="text-[14px] text-tertiary">{ta("analyticsCostMixEmpty")}</div>
              ) : (
                (data?.cost_mix ?? []).map((item) => (
                  <div key={item.label}>
                    <div className="flex items-center justify-between text-[14px]">
                      <span className="text-secondary">{item.label}</span>
                      <span className="text-primary tabular-mono">{item.pct}%</span>
                    </div>
                    <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-elevated">
                      <div className="h-full bg-accent" style={{ width: `${item.pct}%` }} />
                    </div>
                  </div>
                ))
              )}
            </div>
          </div>
          <div className="border-t border-hairline pt-4 text-[14px] text-secondary">
            <div className="flex items-center justify-between">
              <span>{ta("analyticsUnknownCostAttempts")}</span>
              <span className="font-medium text-primary tabular-mono">
                {data?.unknown_cost_attempts ?? 0}
              </span>
            </div>
            <div className="mt-1.5 flex items-center justify-between">
              <span>{ta("analyticsMarginAlerts")}</span>
              <span className="font-medium text-primary">{ta("analyticsRoutesCount").replace("{count}", String(alerts.length))}</span>
            </div>
          </div>
        </Panel>
      </div>

      <Panel>
        <PanelHeader
          title={ta("analyticsAlerts")}
          action={
            <span className="text-[12px] text-tertiary">{ta("analyticsRoutesCount").replace("{count}", String(alerts.length))}</span>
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

      <Panel>
        <PanelHeader
          title={ta("analyticsProviderSettlement")}
          action={
            <span className="text-[12px] text-tertiary">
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
    </div>
  );
}
