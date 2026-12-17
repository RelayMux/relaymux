import { Activity, RefreshCw } from "lucide-react";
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
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import type { AdminMessageKey } from "./i18n";
import type {
  AdminDashboardResponse,
  AdminDashboardWindow,
  AdminOpenCircuit,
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
        className="rounded-none border-0"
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
  const [loading, setLoading] = useState(true);
  const [errMsg, setErrMsg] = useState("");

  const load = useCallback(async () => {
    setLoading(true);
    setErrMsg("");
    try {
      const res = await apiRequest<AdminDashboardResponse>("/api/v1/admin/dashboard");
      setData(res);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to load dashboard metrics");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const circuitCols: ColumnDef<AdminOpenCircuit>[] = [
    {
      key: "provider",
      header: "Provider",
      cell: (r) => <span className="font-medium text-primary">{r.provider_name}</span>,
    },
    {
      key: "until",
      header: "Circuit Open Until",
      mono: true,
      cell: (r) => new Date(r.circuit_open_until).toLocaleString(),
    },
    {
      key: "error",
      header: "Last Error",
      mono: true,
      cell: (r) => <span className="text-[12px] text-secondary">{r.last_error || "--"}</span>,
    },
  ];

  const currency = data?.base_currency || "";
  const healthy = Boolean(data && data.health.status === "ok");
  const openCircuits = data?.open_circuits ?? []; const recentAlerts = data?.recent_alerts ?? [];
  return (
    <div data-testid="admin-dashboard" className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
      {errMsg ? (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger"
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
          <Panel className="p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <Activity className="h-4 w-4 text-accent" />
                <h2 className="text-[14px] font-medium text-primary">{ta("dashHealth")}</h2>
                <StatusDot
                  tone={healthy ? "healthy" : "danger"}
                  label={`${data.health.database} · ${data.health.status}`}
                  className="text-secondary"
                />
              </div>
              <Button size="sm" variant="secondary" onClick={() => void load()}>
                <RefreshCw className="h-3.5 w-3.5" />
                <span>{ta("refresh")}</span>
              </Button>
            </div>
            <MetricStrip
              compact
              className="mt-3"
              items={[
                {
                  label: ta("dashDatabase"),
                  value: `${data.health.database} · ${data.health.status}`,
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
                  meta: `Alerts: ${data.margin_alerts_count}`,
                },
                { label: ta("dashActiveTasks"), value: String(data.active_async_tasks) },
                {
                  label: ta("dashActiveUsersSubs"),
                  value: `${data.active_users_count} / ${data.active_subscriptions_count}`,
                },
              ]}
            />
          </Panel>

          <div className="grid grid-cols-1 gap-5 xl:grid-cols-2">
            <WindowPanel title={ta("dashLast24h")} w={data.last_24h} currency={currency} ta={ta} />
            <WindowPanel title={ta("dashLast7d")} w={data.last_7d} currency={currency} ta={ta} />
          </div>

          <Panel>
            <PanelHeader title={ta("dashOpenCircuits")} />
            <div className="overflow-x-auto p-3">
              <DataTable
                columns={circuitCols}
                rows={openCircuits}
                rowKey={(r) => r.provider_id}
                emptyMessage={ta("dashOpenCircuitsEmpty")}
                className="border-0"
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
                <div className="p-4 text-[12px] text-tertiary">{ta("dashNoAlerts")}</div>
              ) : (
                recentAlerts.slice(0, 10).map((a) => (
                  <div
                    key={a.route_id}
                    className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 text-[12px]"
                  >
                    <div className="min-w-0">
                      <div className="truncate font-medium text-primary tabular-mono">{a.model_id}</div>
                      <div className="truncate text-[11px] text-tertiary">
                        {a.provider_name} · {a.route_id}
                      </div>
                    </div>
                    <Badge tone={a.status === "margin_inversion" ? "danger" : "warning"}>{a.status}</Badge>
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
