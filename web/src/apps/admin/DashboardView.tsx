import { Activity, RefreshCw } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  DonutShareChart,
  HorizontalRankChart,
  InteractiveTrendChart,
  type DonutSlice,
  type RankChartItem,
  type TrendSeries,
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
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel } from "./adminEnums";
import type { AdminMessageKey } from "./i18n";
import type {
  AdminDashboardResponse,
  AdminDashboardWindow,
  AdminOpenCircuit,
  MarginAnalyticsResponse,
} from "./types";

function marginPct(bps: number): string {
  return `${(bps / 100).toFixed(1)}%`;
}
function WindowPanel({
  title,
  w,
  currency,
  ta,
}: {
  title: string;
  w: AdminDashboardWindow;
  currency: string;
  ta: (key: AdminMessageKey) => string;
}) {
  return (
    <Panel>
      <PanelHeader title={title} />
      <MetricStrip
        framed={false}
        items={[
          { label: ta("dashRevenue"), value: formatMicroAmount(w.revenue_micro, currency), tone: "accent" },
          { label: ta("dashUpstreamCost"), value: formatMicroAmount(w.cost_micro, currency) },
          {
            label: ta("dashBlendedMargin"),
            value: marginPct(w.margin_bps),
            tone: w.margin_bps >= 0 ? "healthy" : "danger",
          },
          {
            label: ta("dashRequestsErrors"),
            value: `${w.requests.toLocaleString()} / ${w.errors.toLocaleString()}`,
            tone: w.errors > 0 ? "warning" : "default",
          },
        ]}
      />
    </Panel>
  );
}

export function DashboardView({
  ta,
  onNavigateSection,
}: {
  ta: (key: AdminMessageKey) => string;
  onNavigateSection: (id: string) => void;
}) {
  const [data, setData] = useState<AdminDashboardResponse | null>(null);
  const [marginData, setMarginData] = useState<MarginAnalyticsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [errMsg, setErrMsg] = useState("");

  const load = useCallback(async () => {
    setLoading(true);
    setErrMsg("");
    try {
      const [res, margin] = await Promise.all([
        apiRequest<AdminDashboardResponse>("/api/v1/admin/dashboard"),
        apiRequest<MarginAnalyticsResponse>("/api/v1/admin/analytics/margin?days=7").catch(() => null),
      ]);
      setData(res);
      setMarginData(margin);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("dashLoadFailed"));
    } finally {
      setLoading(false);
    }
  }, [ta]);

  useEffect(() => {
    void load();
  }, [load]);

  const circuitCols: ColumnDef<AdminOpenCircuit>[] = [
    {
      key: "provider",
      header: ta("providerLabel"),
      cell: (r) => <span className="font-medium text-primary">{r.provider_name}</span>,
    },
    {
      key: "until",
      header: ta("dashCircuitUntil"),
      cell: (r) => new Date(r.circuit_open_until).toLocaleString(),
    },
    {
      key: "error",
      header: ta("dashLastError"),
      cell: (r) => <span className="text-secondary">{r.last_error || "--"}</span>,
    },
  ];

  const currency = data?.base_currency || "";
  const healthy = Boolean(data && data.health.status === "ok");
  const openCircuits = data?.open_circuits ?? []; const recentAlerts = data?.recent_alerts ?? [];
  const marginDaily = marginData?.daily ?? [];
  const trendSeries: TrendSeries[] = [
    {
      key: "revenue",
      label: ta("dashRevenue"),
      tone: "accent",
      values: marginDaily.map((d) => d.revenue_micro),
    },
    {
      key: "cost",
      label: ta("analyticsUpstreamCost"),
      tone: "secondary",
      values: marginDaily.map((d) => d.cost_micro),
    },
  ];
  const allRevenueSlices: DonutSlice[] = [
    {
      id: "payg",
      label: ta("analyticsPayg"),
      value: marginData?.payg_revenue_micro ?? 0,
      tone: "accent",
    },
    {
      id: "sub",
      label: ta("analyticsSub"),
      value: marginData?.subscription_revenue_micro ?? 0,
      tone: "healthy",
    },
  ];
  const revenueSlices = allRevenueSlices.filter((slice) => slice.value > 0);
  const providerItems: RankChartItem[] = [...(marginData?.providers ?? [])]
    .filter((p) => p.total_cost_micro > 0)
    .sort((a, b) => b.total_cost_micro - a.total_cost_micro)
    .slice(0, 6)
    .map((p) => ({
      id: p.provider_id,
      label: p.provider_name,
      value: p.total_cost_micro,
      formattedValue: formatMicroAmount(p.total_cost_micro, currency),
      meta: (
        <span className="truncate">
          {ta("telemetryDashRankMeta")
            .replace("{requests}", p.requests.toLocaleString())
            .replace("{margin}", marginPct(p.margin_bps))}
        </span>
      ),
    }));
  return (
    <div data-testid="admin-dashboard" className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader section="dashboard" />
      {errMsg ? (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger"
        >
          <span>{errMsg}</span>
          <Button size="sm" variant="secondary" onClick={() => void load()}>
            {ta("refresh")}
          </Button>
        </div>
      ) : null}

      {!data && loading ? (
        <Panel className="space-y-3 p-5">
          <SkeletonBar className="h-6 w-1/3" />
          <SkeletonBar className="h-20 w-full" />
          <SkeletonBar className="h-20 w-full" />
        </Panel>
      ) : null}

      {data ? (
        <>
          <Panel className="p-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <Activity className="h-4 w-4 text-accent" />
                <h2 className="text-[16px] font-semibold text-primary">{ta("dashHealth")}</h2>
                <StatusDot
                  tone={healthy ? "healthy" : "danger"}
                  label={`${data.health.database} · ${adminEnumLabel(ta, data.health.status)}`}
                  className="text-secondary"
                />
              </div>
              <Button variant="secondary" onClick={() => void load()}>
                <RefreshCw className="h-3.5 w-3.5" />
                <span>{ta("refresh")}</span>
              </Button>
            </div>
            <MetricStrip
              compact
              framed={false}
              className="mt-4"
              items={[
                {
                  label: ta("dashDatabase"),
                  value: `${data.health.database} · ${adminEnumLabel(ta, data.health.status)}`,
                  tone: healthy ? "healthy" : "danger",
                },
                {
                  label: ta("dashOpenCircuits"),
                  value: String(openCircuits.length),
                  tone: openCircuits.length > 0 ? "danger" : "default",
                },
                {
                  label: ta("dashGuardBlocks24h"),
                  value: String(data.margin_guard_blocks_24h),
                  tone: data.margin_guard_blocks_24h > 0 ? "warning" : "default",
                  meta: `${ta("dashAlertsLabel")}: ${data.margin_alerts_count}`,
                },
                { label: ta("dashActiveTasks"), value: String(data.active_async_tasks) },
                {
                  label: ta("dashActiveUsersSubs"),
                  value: `${data.active_users_count} / ${data.active_subscriptions_count}`,
                },
              ]}
            />
          </Panel>

          <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
            <WindowPanel title={ta("dashLast24h")} w={data.last_24h} currency={currency} ta={ta} />
            <WindowPanel title={ta("dashLast7d")} w={data.last_7d} currency={currency} ta={ta} />
          </div>

          <div className="grid grid-cols-1 gap-6 xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
            <Panel className="p-5">
              <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryDashTrendTitle")}</h2>
              <p className="mt-1 text-[14px] leading-5 text-secondary">{ta("telemetryDashTrendSubtitle")}</p>
              <InteractiveTrendChart
                className="mt-4"
                labels={marginDaily.map((d) => d.date.slice(5))}
                series={trendSeries}
                height={210}
                formatValue={(value) => formatMicroAmount(value, currency)}
                emptyMessage={ta("telemetryEmptyData")}
              />
            </Panel>
            <Panel className="p-5">
              <h2 className="text-[16px] font-semibold text-primary">{ta("analyticsRevenueSplit")}</h2>
              <DonutShareChart
                className="mt-4"
                slices={revenueSlices}
                centerLabel={ta("dashLast7d")}
                formatValue={(value) => formatMicroAmount(value, currency)}
                emptyMessage={ta("telemetryEmptyData")}
              />
            </Panel>
          </div>

          <Panel className="p-5">
            <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryDashRankTitle")}</h2>
            <HorizontalRankChart
              className="mt-4"
              items={providerItems}
              emptyMessage={ta("telemetryDashRankEmpty")}
            />
          </Panel>

          <Panel>
            <PanelHeader title={ta("dashOpenCircuits")} />
            <div className="overflow-x-auto p-4 md:p-5">
              <DataTable
                columns={circuitCols}
                rows={openCircuits}
                rowKey={(r) => r.provider_id}
                emptyMessage={ta("dashOpenCircuitsEmpty")}
                framed={false}
              />
            </div>
          </Panel>

          <Panel>
            <PanelHeader
              title={ta("dashRecentAlerts")}
              action={
                <div className="flex flex-wrap items-center gap-1.5">
                  <Button size="sm" variant="secondary" onClick={() => onNavigateSection("models")}>
                    {ta("modelsRoutes")}
                  </Button>
                  <Button size="sm" variant="secondary" onClick={() => onNavigateSection("providers")}>
                    {ta("providersEgress")}
                  </Button>
                  <Button size="sm" variant="secondary" onClick={() => onNavigateSection("logs")}>
                    {ta("requestLogs")}
                  </Button>
                </div>
              }
            />
            <div className="divide-y divide-hairline">
              {recentAlerts.length === 0 ? (
                <div className="p-5 text-[14px] text-tertiary">{ta("dashNoAlerts")}</div>
              ) : (
                recentAlerts.slice(0, 10).map((a) => (
                  <div
                    key={a.route_id}
                    className="flex flex-wrap items-center justify-between gap-2 px-5 py-3 text-[14px]"
                  >
                    <div className="min-w-0">
                      <div className="truncate font-medium text-primary tabular-mono">{a.model_id}</div>
                      <div className="truncate text-[12px] text-tertiary">
                        {a.provider_name} · {a.route_id}
                      </div>
                    </div>
                    <Badge tone={a.status === "margin_inversion" ? "danger" : "warning"}>{adminEnumLabel(ta, a.status)}</Badge>
                  </div>
                ))
              )}
            </div>
          </Panel>
        </>
      ) : null}
    </div>
  );
}
