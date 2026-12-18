import { Activity, RefreshCw, TrendingUp, Users, Wallet } from "lucide-react";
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
  Alert,
  Badge,
  Button,
  DataTable,
  KpiCard,
  Panel,
  PanelHeader,
  SkeletonBar,
  StatusDot,
  Typography,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import type { AdminMessageKey } from "./i18n";
import type {
  AdminDashboardResponse,
  AdminOpenCircuit,
  MarginAnalyticsResponse,
} from "./types";

function marginPct(bps: number): string {
  return `${(bps / 100).toFixed(1)}%`;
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
      cell: (r) => <span className="font-medium text-arco-text-1">{r.provider_name}</span>,
    },
    {
      key: "until",
      header: ta("dashCircuitUntil"),
      cell: (r) => new Date(r.circuit_open_until).toLocaleString(),
    },
    {
      key: "error",
      header: ta("dashLastError"),
      cell: (r) => <span className="break-words text-arco-text-2">{r.last_error || "--"}</span>,
    },
  ];

  const currency = data?.base_currency || "";
  const healthy = Boolean(data && data.health.status === "ok");
  const openCircuits = data?.open_circuits ?? [];
  const recentAlerts = data?.recent_alerts ?? [];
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
    <div
      data-testid="admin-dashboard"
      aria-busy={loading}
      className="w-full min-w-0 space-y-5 px-6 pt-3 pb-6"
    >
      <header className="flex flex-wrap items-center justify-between gap-3">
        <Typography.Title
          heading={5}
          aria-level={1}
          style={{ margin: 0 }}
          className="text-[20px] leading-[1.4] font-semibold text-arco-text-1"
        >
          {ta("dashboard")}
        </Typography.Title>
        <div className="flex flex-wrap items-center gap-2.5">
          {data ? (
            <span className="inline-flex h-8 items-center rounded-arco-medium bg-arco-fill-1 px-3 text-[12px] text-arco-text-2">
              <StatusDot
                tone={healthy ? "healthy" : "danger"}
                label={`${data.health.database} · ${adminEnumLabel(ta, data.health.status)}`}
              />
            </span>
          ) : null}
          <Button variant="secondary" loading={loading} onClick={() => void load()}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{ta("refresh")}</span>
          </Button>
        </div>
      </header>

      {errMsg ? (
        <Alert
          type="error"
          content={errMsg}
          action={
            <Button size="sm" variant="secondary" onClick={() => void load()}>
              {ta("refresh")}
            </Button>
          }
        />
      ) : null}

      {!data && loading ? (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
          {[0, 1, 2, 3].map((idx) => (
            <div key={idx} className="rounded-arco-large bg-arco-fill-1 p-4">
              <SkeletonBar className="h-4 w-1/2" />
              <SkeletonBar className="mt-3 h-7 w-2/3" />
              <SkeletonBar className="mt-2 h-3.5 w-3/4" />
            </div>
          ))}
        </div>
      ) : null}

      {data ? (
        <div className="space-y-4">
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <KpiCard
              icon={<Wallet className="h-4 w-4" />}
              iconTone="accent"
              label={`${ta("dashRevenue")} (${ta("dashLast7d")})`}
              value={formatMicroAmount(data.last_7d.revenue_micro, currency)}
              meta={`${ta("dashLast24h")}: ${formatMicroAmount(data.last_24h.revenue_micro, currency)}`}
            />
            <KpiCard
              icon={<TrendingUp className="h-4 w-4" />}
              iconTone={data.last_7d.margin_bps >= 0 ? "healthy" : "danger"}
              label={`${ta("dashBlendedMargin")} (${ta("dashLast7d")})`}
              value={marginPct(data.last_7d.margin_bps)}
              meta={`${ta("dashUpstreamCost")}: ${formatMicroAmount(data.last_7d.cost_micro, currency)} · 24h ${marginPct(data.last_24h.margin_bps)}`}
            />
            <KpiCard
              icon={<Activity className="h-4 w-4" />}
              iconTone={data.last_7d.errors > 0 ? "warning" : "accent"}
              label={`${ta("dashRequestsErrors")} (${ta("dashLast7d")})`}
              value={`${data.last_7d.requests.toLocaleString()} / ${data.last_7d.errors.toLocaleString()}`}
              meta={`${ta("dashLast24h")}: ${data.last_24h.requests.toLocaleString()} / ${data.last_24h.errors.toLocaleString()}`}
            />
            <KpiCard
              icon={<Users className="h-4 w-4" />}
              iconTone={openCircuits.length > 0 || data.margin_guard_blocks_24h > 0 ? "warning" : "neutral"}
              label={ta("dashActiveUsersSubs")}
              value={`${data.active_users_count} / ${data.active_subscriptions_count}`}
              meta={`${ta("dashOpenCircuits")}: ${openCircuits.length} · ${ta("dashGuardBlocks24h")}: ${data.margin_guard_blocks_24h} · ${ta("dashActiveTasks")}: ${data.active_async_tasks}`}
            />
          </div>

          <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)]">
            <Panel className="min-w-0">
              <PanelHeader
                title={ta("telemetryDashTrendTitle")}
                subtitle={ta("telemetryDashTrendSubtitle")}
              />
              <div className="px-5 pt-2 pb-5">
                <InteractiveTrendChart
                  labels={marginDaily.map((d) => d.date.slice(5))}
                  series={trendSeries}
                  height={230}
                  formatValue={(value) => formatMicroAmount(value, currency)}
                  emptyMessage={ta("telemetryEmptyData")}
                />
              </div>
            </Panel>

            <Panel className="flex min-w-0 flex-col">
              <PanelHeader title={ta("analyticsRevenueSplit")} />
              <div className="flex flex-1 flex-col justify-center px-5 pt-2 pb-5">
                <DonutShareChart
                  slices={revenueSlices}
                  centerLabel={ta("dashLast7d")}
                  formatValue={(value) => formatMicroAmount(value, currency)}
                  emptyMessage={ta("telemetryEmptyData")}
                />
              </div>
            </Panel>
          </div>

          <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)]">
            <Panel className="min-w-0">
              <PanelHeader title={ta("telemetryDashRankTitle")} />
              <div className="px-5 pt-2 pb-5">
                <HorizontalRankChart
                  items={providerItems}
                  emptyMessage={ta("telemetryDashRankEmpty")}
                />
              </div>
            </Panel>

            <Panel className="flex min-w-0 flex-col justify-between">
              <div>
                <PanelHeader
                  title={ta("dashRecentAlerts")}
                  action={
                    <div className="flex items-center gap-2">
                      <Badge tone={openCircuits.length > 0 ? "danger" : "neutral"}>
                        {ta("dashOpenCircuits")}: {openCircuits.length}
                      </Badge>
                      <Badge tone={recentAlerts.length > 0 ? "warning" : "neutral"}>
                        {recentAlerts.length}
                      </Badge>
                    </div>
                  }
                />
                {openCircuits.length > 0 ? (
                  <div className="px-5 pt-2">
                    <DataTable
                      columns={circuitCols}
                      rows={openCircuits}
                      rowKey={(r) => r.provider_id}
                      emptyMessage={ta("dashOpenCircuitsEmpty")}
                      framed={false}
                    />
                  </div>
                ) : null}
                <div className="flex flex-col px-2 pt-2">
                  {recentAlerts.length === 0 ? (
                    <div className="px-3 py-6 text-[13px] text-arco-text-3">{ta("dashNoAlerts")}</div>
                  ) : (
                    recentAlerts.slice(0, 6).map((a) => (
                      <div
                        key={a.route_id}
                        className="flex flex-wrap items-center justify-between gap-2 rounded-arco-medium px-3 py-2.5 text-[13px] transition-colors hover:bg-arco-fill-1"
                      >
                        <div className="min-w-0">
                          <div className="truncate font-medium text-arco-text-1">{a.model_id}</div>
                          <div className="truncate text-[12px] text-arco-text-3">
                            {a.provider_name} · {a.route_id}
                          </div>
                        </div>
                        <Badge tone={a.status === "margin_inversion" ? "danger" : "warning"}>
                          {adminEnumLabel(ta, a.status)}
                        </Badge>
                      </div>
                    ))
                  )}
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2 border-t border-arco-border-1 px-5 py-3">
                <span className="text-[12px] text-arco-text-3">{ta("dashQuickNav")}</span>
                <Button size="sm" variant="ghost" className="h-7 px-2 text-[12px]" onClick={() => onNavigateSection("models")}>
                  {ta("modelsRoutes")}
                </Button>
                <Button size="sm" variant="ghost" className="h-7 px-2 text-[12px]" onClick={() => onNavigateSection("providers")}>
                  {ta("providersEgress")}
                </Button>
                <Button size="sm" variant="ghost" className="h-7 px-2 text-[12px]" onClick={() => onNavigateSection("logs")}>
                  {ta("requestLogs")}
                </Button>
              </div>
            </Panel>
          </div>
        </div>
      ) : null}
    </div>
  );
}
