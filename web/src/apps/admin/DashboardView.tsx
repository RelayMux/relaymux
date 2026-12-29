import {
  Activity,
  ArrowUpRight,
  Gauge,
  RefreshCw,
  TrendingUp,
  Users,
  Wallet,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { InteractiveTrendChart, type TrendSeries } from "@/components/charts";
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
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useReferenceMoney } from "@/lib/display-currency-context";
import { adminEnumLabel } from "./adminEnums";
import type { AdminMessageKey } from "./i18n";
import { formatCount, formatNullableBps } from "./telemetry";
import type {
  AdminDashboardResponse,
  AdminOpenCircuit,
  MarginAnalyticsResponse,
} from "./types";
import type { RuntimeOpsResponse } from "./types-runtime-ops";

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
  const [runtimeData, setRuntimeData] = useState<RuntimeOpsResponse | null>(null);
  const referenceMoney = useReferenceMoney();
  const [loading, setLoading] = useState(true);
  const [errMsg, setErrMsg] = useState("");

  const load = useCallback(async () => {
    setLoading(true);
    setErrMsg("");
    try {
      const [res, margin, runtime] = await Promise.all([
        apiRequest<AdminDashboardResponse>("/api/v1/admin/dashboard"),
        apiRequest<MarginAnalyticsResponse>("/api/v1/admin/analytics/margin?days=7").catch(() => null),
        apiRequest<RuntimeOpsResponse>("/api/v1/admin/ops/runtime").catch(() => null),
      ]);
      setData(res);
      setMarginData(margin);
      setRuntimeData(runtime);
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
      cell: (r) => <span className="font-medium text-fg">{r.provider_name}</span>,
    },
    {
      key: "until",
      header: ta("dashCircuitUntil"),
      cell: (r) => new Date(r.circuit_open_until).toLocaleString(),
    },
    {
      key: "error",
      header: ta("dashLastError"),
      cell: (r) => <span className="break-words text-fg-2">{r.last_error || "--"}</span>,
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

  const runtimeTone =
    runtimeData?.status === "critical"
      ? "danger"
      : runtimeData?.status === "degraded"
        ? "warning"
        : "healthy";

  const runtimeSummary = runtimeData
    ? ta("runtimeHealthBannerSummary")
        .replace("{sla}", formatNullableBps(runtimeData.windows.last_5m.sla_bps))
        .replace("{rpm}", formatCount(runtimeData.windows.last_5m.rpm_current_1m))
        .replace("{active}", formatCount(runtimeData.ratelimit.active_in_flight))
        .replace("{queue}", formatCount(runtimeData.ratelimit.queued_waiters))
        .replace("{gw429}", formatCount(runtimeData.windows.last_5m.errors.gateway_429_total))
        .replace("{circuits}", formatCount(runtimeData.router.open_circuits_count))
        .replace("{dbInUse}", String(runtimeData.db_pool.in_use))
        .replace("{dbMax}", String(runtimeData.db_pool.max_open_conns))
    : "";

  return (
    <div
      data-testid="admin-dashboard"
      aria-busy={loading}
      className="w-full min-w-0 space-y-6 px-6 pt-3 pb-6"
    >
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-xl font-bold tracking-(--tracking-display) text-fg">
          {ta("dashboard")}
        </h1>
        <div className="flex flex-wrap items-center gap-2.5">
          {data ? (
            <span className="inline-flex h-8 items-center rounded-md bg-surface px-3 text-[12px] text-fg-2">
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

      {runtimeData ? (
        <button
          type="button"
          data-testid="dashboard-runtime-strip"
          onClick={() => onNavigateSection("runtime")}
          className="flex w-full min-w-0 cursor-pointer flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-card px-4 py-3 text-left transition-colors hover:border-primary/50 hover:bg-surface focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary"
        >
          <div className="flex min-w-0 flex-wrap items-center gap-2.5">
            <Gauge className="h-4 w-4 shrink-0 text-primary" />
            <StatusDot
              tone={runtimeTone}
              label={`${ta("runtimeHealthBannerLabel")} · ${adminEnumLabel(ta, runtimeData.status)}`}
            />
            <span className="min-w-0 break-words font-mono text-[12px] text-fg-2 tabular-nums">
              {runtimeSummary}
            </span>
          </div>
          <span className="inline-flex shrink-0 items-center gap-1 text-[12px] font-medium text-primary">
            <span>{ta("runtimeHealthBannerOpen")}</span>
            <ArrowUpRight className="h-3.5 w-3.5" />
          </span>
        </button>
      ) : null}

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
            <div key={idx} className="rounded-xl bg-surface p-4">
              <SkeletonBar className="h-4 w-1/2" />
              <SkeletonBar className="mt-3 h-7 w-2/3" />
              <SkeletonBar className="mt-2 h-3.5 w-3/4" />
            </div>
          ))}
        </div>
      ) : null}

      {data ? (
        <div className="space-y-6">
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <KpiCard
              surface="card"
              icon={<Wallet className="h-4 w-4" />}
              iconTone="accent"
              label={`${ta("dashRevenue")} (${ta("dashLast7d")})`}
              value={referenceMoney(data.last_7d.revenue_micro, currency)}
              meta={`${ta("dashLast24h")}: ${referenceMoney(data.last_24h.revenue_micro, currency)}`}
            />
            <KpiCard
              surface="card"
              icon={<TrendingUp className="h-4 w-4" />}
              iconTone={data.last_7d.margin_bps >= 0 ? "healthy" : "danger"}
              label={`${ta("dashBlendedMargin")} (${ta("dashLast7d")})`}
              value={marginPct(data.last_7d.margin_bps)}
              meta={`${ta("dashUpstreamCost")}: ${referenceMoney(data.last_7d.cost_micro, currency)} · 24h ${marginPct(data.last_24h.margin_bps)}`}
            />
            <KpiCard
              surface="card"
              icon={<Activity className="h-4 w-4" />}
              iconTone={data.last_7d.errors > 0 ? "warning" : "accent"}
              label={`${ta("dashRequestsErrors")} (${ta("dashLast7d")})`}
              value={`${data.last_7d.requests.toLocaleString()} / ${data.last_7d.errors.toLocaleString()}`}
              meta={`${ta("dashLast24h")}: ${data.last_24h.requests.toLocaleString()} / ${data.last_24h.errors.toLocaleString()}`}
            />
            <KpiCard
              surface="card"
              icon={<Users className="h-4 w-4" />}
              iconTone="neutral"
              label={ta("dashActiveUsersSubs")}
              value={`${data.active_users_count} / ${data.active_subscriptions_count}`}
              meta={ta("dashActiveTasksLabel").replace("{count}", String(data.active_async_tasks))}
            />
          </div>

          <Panel className="min-w-0">
            <PanelHeader
              title={ta("telemetryDashTrendTitle")}
              subtitle={ta("telemetryDashTrendSubtitle")}
              action={
                <div className="flex flex-wrap items-center gap-1.5">
                  <Button size="sm" variant="ghost" className="h-7 px-2 text-[12px]" onClick={() => onNavigateSection("analytics")}>
                    {ta("dashOpenMarginAnalytics")}
                  </Button>
                  <Button size="sm" variant="ghost" className="h-7 px-2 text-[12px]" onClick={() => onNavigateSection("telemetry")}>
                    {ta("dashOpenUsageAnalytics")}
                  </Button>
                </div>
              }
            />
            <div className="px-5 pt-2 pb-5">
              <InteractiveTrendChart
                labels={marginDaily.map((d) => d.date.slice(5))}
                series={trendSeries}
                height={220}
                formatValue={(value) => referenceMoney(value, currency)}
                emptyMessage={ta("telemetryEmptyData")}
              />
            </div>
          </Panel>

          <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
            <Panel className="flex min-w-0 flex-col justify-between" data-testid="dashboard-runtime-circuits">
              <div>
                <PanelHeader
                  title={ta("dashRuntimeCircuitsTitle")}
                  subtitle={ta("dashRuntimeCircuitsSubtitle")}
                  action={
                    <Badge tone={openCircuits.length > 0 ? "danger" : "healthy"}>
                      {ta("dashOpenCircuits")}: {openCircuits.length}
                    </Badge>
                  }
                />
                <div className="overflow-x-auto px-5 pt-2 pb-4">
                  <DataTable
                    columns={circuitCols}
                    rows={openCircuits}
                    rowKey={(r) => r.provider_id}
                    emptyMessage={ta("dashOpenCircuitsEmpty")}
                    framed={false}
                  />
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2 border-t border-border px-5 py-3">
                <Button size="sm" variant="ghost" className="h-7 px-2 text-[12px]" onClick={() => onNavigateSection("runtime")}>
                  {ta("runtimeOps")}
                </Button>
                <Button size="sm" variant="ghost" className="h-7 px-2 text-[12px]" onClick={() => onNavigateSection("providers")}>
                  {ta("providersEgress")}
                </Button>
                <Button size="sm" variant="ghost" className="h-7 px-2 text-[12px]" onClick={() => onNavigateSection("logs")}>
                  {ta("requestLogs")}
                </Button>
              </div>
            </Panel>

            <Panel className="flex min-w-0 flex-col justify-between" data-testid="dashboard-static-alerts">
              <div>
                <PanelHeader
                  title={ta("dashStaticAlertsTitle")}
                  subtitle={ta("dashStaticAlertsSubtitle")}
                  action={
                    <div className="flex items-center gap-2">
                      <Badge tone={data.margin_guard_blocks_24h > 0 ? "warning" : "neutral"}>
                        {ta("dashGuardBlocks24h")}: {data.margin_guard_blocks_24h}
                      </Badge>
                      <Badge tone={recentAlerts.length > 0 ? "warning" : "neutral"}>
                        {recentAlerts.length}
                      </Badge>
                    </div>
                  }
                />
                <div className="flex flex-col px-2 pt-2 pb-3">
                  {recentAlerts.length === 0 ? (
                    <div className="px-3 py-6 text-[13px] text-fg-2">{ta("dashNoAlerts")}</div>
                  ) : (
                    recentAlerts.slice(0, 6).map((a) => (
                      <div
                        key={a.route_id}
                        className="flex flex-wrap items-center justify-between gap-2 rounded-md px-3 py-2.5 text-[13px] transition-colors hover:bg-surface"
                      >
                        <div className="min-w-0">
                          <div className="truncate font-medium text-fg">{a.model_id}</div>
                          <div className="truncate text-[12px] text-fg-2">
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
              <div className="flex flex-wrap items-center gap-2 border-t border-border px-5 py-3">
                <Button size="sm" variant="ghost" className="h-7 px-2 text-[12px]" onClick={() => onNavigateSection("models")}>
                  {ta("modelsRoutes")}
                </Button>
                <Button size="sm" variant="ghost" className="h-7 px-2 text-[12px]" onClick={() => onNavigateSection("analytics")}>
                  {ta("marginAnalytics")}
                </Button>
              </div>
            </Panel>
          </div>
        </div>
      ) : null}
    </div>
  );
}
