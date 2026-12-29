import {
  Activity,
  ArrowUpRight,
  Gauge,
  Pause,
  Play,
  RefreshCw,
  ShieldAlert,
  Timer,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { InteractiveTrendChart, type TrendSeries } from "@/components/charts";
import {
  Alert,
  Badge,
  Button,
  KpiCard,
  Panel,
  PanelHeader,
  SkeletonBar,
  StatusDot,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { cn } from "@/lib/cn";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel } from "./adminEnums";
import { useStableAdminText } from "./adminStableText";
import { RuntimeOpsPanels } from "./RuntimeOpsPanels";
import { formatCount, formatNullableBps, type LogsDrilldownInput } from "./telemetry";
import type { RuntimeOpsResponse } from "./types-runtime-ops";

function formatMs(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return "--";
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)}s`;
  return `${Math.round(ms)}ms`;
}

function minuteLabel(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return `${String(d.getUTCHours()).padStart(2, "0")}:${String(d.getUTCMinutes()).padStart(2, "0")}`;
}

export function RuntimeOpsView({
  onOpenLogs,
}: {
  onOpenLogs: (drilldown: LogsDrilldownInput) => void;
}) {
  const ta = useStableAdminText();
  const seqRef = useRef(0);
  const [windowKey, setWindowKey] = useState<"5m" | "60m">("5m");
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [data, setData] = useState<RuntimeOpsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [errMsg, setErrMsg] = useState("");

  const load = useCallback(
    async (silent = false) => {
      const reqId = ++seqRef.current;
      if (!silent) setLoading(true);
      setErrMsg("");
      try {
        const res = await apiRequest<RuntimeOpsResponse>("/api/v1/admin/ops/runtime");
        if (reqId !== seqRef.current) return;
        setData(res);
      } catch (err) {
        if (reqId !== seqRef.current) return;
        setErrMsg(err instanceof ApiError ? err.message : ta("runtimeLoadFailed"));
      } finally {
        if (reqId === seqRef.current) setLoading(false);
      }
    },
    [ta],
  );

  useEffect(() => {
    void load(false);
  }, [load]);

  useEffect(() => {
    if (!autoRefresh) return undefined;
    const timer = window.setInterval(() => {
      if (!document.hidden) void load(true);
    }, 5000);
    return () => window.clearInterval(timer);
  }, [autoRefresh, load]);

  const win = data ? (windowKey === "5m" ? data.windows.last_5m : data.windows.last_60m) : null;
  const series = data?.series_60m ?? [];
  const labels = series.map((pt) => minuteLabel(pt.ts));

  const trafficSeries: TrendSeries[] = [
    { key: "req", label: ta("runtimeSeriesRequests"), tone: "accent", values: series.map((p) => p.requests) },
    { key: "gw429", label: ta("runtimeSeriesGw429"), tone: "warning", values: series.map((p) => p.gateway_429) },
    {
      key: "up_err",
      label: ta("runtimeSeriesUpErr"),
      tone: "danger",
      values: series.map((p) => p.upstream_429 + p.upstream_5xx + p.upstream_network_err),
    },
    { key: "c499", label: ta("runtimeSeriesClient499"), tone: "secondary", values: series.map((p) => p.client_499) },
  ];

  const latencySeries: TrendSeries[] = [
    { key: "ttft95", label: ta("runtimeSeriesTtftP95"), tone: "warning", values: series.map((p) => p.ttft_p95_ms) },
    { key: "shaping", label: ta("runtimeSeriesShaping"), tone: "accent", values: series.map((p) => p.shaping_switches) },
    { key: "retries", label: ta("runtimeSeriesRetries"), tone: "secondary", values: series.map((p) => p.retries) },
  ];

  const healthTone =
    data?.status === "critical" ? "danger" : data?.status === "degraded" ? "warning" : "healthy";
  const updatedTime = data ? new Date(data.generated_at).toLocaleTimeString() : "--";

  const errorCards = win
    ? [
        {
          id: "gw429",
          label: ta("runtimeGw429Title"),
          value: win.errors.gateway_429_total,
          meta: ta("runtimeGw429Breakdown")
            .replace("{conc}", String(win.errors.gateway_429_concurrency))
            .replace("{rpm}", String(win.errors.gateway_429_rpm))
            .replace("{tpm}", String(win.errors.gateway_429_tpm))
            .replace("{qto}", String(win.errors.gateway_429_queue_timeout)),
          tone: win.errors.gateway_429_total > 0 ? ("warning" as const) : ("neutral" as const),
          onClick: undefined,
        },
        {
          id: "up429",
          label: ta("runtimeUpstream429"),
          value: win.errors.upstream_429,
          meta: ta("runtimeDrilldownLogs"),
          tone: win.errors.upstream_429 > 0 ? ("warning" as const) : ("neutral" as const),
          onClick: () => onOpenLogs({ days: 1, status: "error" }),
        },
        {
          id: "up5xx",
          label: ta("runtimeUpstream5xx"),
          value: win.errors.upstream_5xx,
          meta: ta("runtimeDrilldownLogs"),
          tone: win.errors.upstream_5xx > 0 ? ("danger" as const) : ("neutral" as const),
          onClick: () => onOpenLogs({ days: 1, status: "error" }),
        },
        {
          id: "upnet",
          label: ta("runtimeUpstreamNet"),
          value: win.errors.upstream_network_err,
          meta: ta("runtimeDrilldownLogs"),
          tone: win.errors.upstream_network_err > 0 ? ("danger" as const) : ("neutral" as const),
          onClick: () => onOpenLogs({ days: 1, status: "error" }),
        },
        {
          id: "c499",
          label: ta("runtimeClient499"),
          value: win.errors.client_aborted_499,
          meta: ta("runtimeDrilldownLogs"),
          tone: win.errors.client_aborted_499 > 0 ? ("warning" as const) : ("neutral" as const),
          onClick: () => onOpenLogs({ days: 1, status: "error", errorCode: "client_aborted" }),
        },
        {
          id: "c4xx",
          label: ta("runtimeClient4xx"),
          value: win.errors.client_4xx,
          meta: "--",
          tone: "neutral" as const,
          onClick: undefined,
        },
      ]
    : [];

  return (
    <div
      data-testid="admin-runtime-ops"
      aria-busy={loading}
      className="w-full min-w-0 space-y-6 px-6 pt-3 pb-6"
    >
      <AdminPageHeader
        section="runtime"
        actions={
          <div className="flex flex-wrap items-center gap-2">
            {data ? (
              <span
                data-testid="runtime-health-status"
                className="inline-flex h-8 items-center gap-2 rounded-md bg-surface px-3 text-[12px] text-fg-2"
              >
                <StatusDot tone={healthTone} label={adminEnumLabel(ta, data.status)} />
                <span className="hidden tabular-nums sm:inline">
                  {ta("runtimeLastUpdated").replace("{time}", updatedTime)}
                </span>
              </span>
            ) : null}

            <div
              role="group"
              aria-label={ta("runtimeOps")}
              className="inline-flex h-8 items-center rounded-md bg-hover p-0.5"
            >
              {(["5m", "60m"] as const).map((k) => {
                const active = windowKey === k;
                return (
                  <button
                    key={k}
                    type="button"
                    data-testid={`runtime-window-${k}`}
                    aria-pressed={active}
                    onClick={() => setWindowKey(k)}
                    className={cn(
                      "h-7 cursor-pointer rounded-sm border-0 px-2.5 text-[12px] leading-none transition-colors focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-primary",
                      active ? "bg-card font-medium text-fg" : "bg-transparent text-fg-2 hover:text-fg",
                    )}
                  >
                    {k === "5m" ? ta("runtimeWindow5m") : ta("runtimeWindow60m")}
                  </button>
                );
              })}
            </div>

            <Button
              variant={autoRefresh ? "secondary" : "ghost"}
              data-testid="runtime-auto-refresh-toggle"
              aria-pressed={autoRefresh}
              onClick={() => setAutoRefresh((v) => !v)}
            >
              {autoRefresh ? <Pause className="h-3.5 w-3.5" /> : <Play className="h-3.5 w-3.5" />}
              <span>{autoRefresh ? ta("runtimeAutoRefreshOn") : ta("runtimeAutoRefreshPaused")}</span>
            </Button>

            <Button
              variant="secondary"
              data-testid="runtime-refresh-btn"
              loading={loading}
              onClick={() => void load(false)}
            >
              <RefreshCw className="h-3.5 w-3.5" />
              <span>{ta("refresh")}</span>
            </Button>
          </div>
        }
      />

      {errMsg ? (
        <Alert
          type="error"
          content={errMsg}
          action={
            <Button size="sm" variant="secondary" onClick={() => void load(false)}>
              {ta("refresh")}
            </Button>
          }
        />
      ) : null}

      {data?.meta_degraded ? <Alert type="warning" content={ta("runtimeMetaDegraded")} /> : null}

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

      {data && win ? (
        <div className="space-y-6">
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <KpiCard
              surface="card"
              icon={<Activity className="h-4 w-4" />}
              iconTone={
                win.sla_bps === null
                  ? "neutral"
                  : win.sla_bps >= 9900
                    ? "healthy"
                    : win.sla_bps >= 9500
                      ? "warning"
                      : "danger"
              }
              label={ta("runtimeLiveSla")}
              value={formatNullableBps(win.sla_bps)}
              meta={`${formatCount(win.success_2xx)} / ${formatCount(win.total_requests)}`}
            />
            <KpiCard
              surface="card"
              icon={<Gauge className="h-4 w-4" />}
              iconTone={data.ratelimit.queued_waiters > 0 ? "warning" : "accent"}
              label={ta("runtimeCurrentRpm")}
              value={formatCount(win.rpm_current_1m)}
              meta={`${ta("runtimeActiveQueue")}: ${data.ratelimit.active_in_flight} / ${data.ratelimit.queued_waiters}`}
            />
            <KpiCard
              surface="card"
              icon={<Timer className="h-4 w-4" />}
              iconTone="accent"
              label={ta("runtimeTtftTitle")}
              value={`${formatMs(win.ttft_p50_ms)} / ${formatMs(win.ttft_p95_ms)}`}
              meta={`P99 ${formatMs(win.ttft_p99_ms)} · ${ta("telemetrySamples").replace("{count}", formatCount(win.ttft_samples))}`}
            />
            <KpiCard
              surface="card"
              icon={<ShieldAlert className="h-4 w-4" />}
              iconTone={
                win.proactive_shaping_switches + win.pre_first_byte_retries > 0 ? "warning" : "neutral"
              }
              label={ta("runtimeShapingRetries")}
              value={`${formatCount(win.proactive_shaping_switches)} / ${formatCount(win.pre_first_byte_retries)}`}
              meta={`${ta("runtimeCircuitTrips")}: ${data.router.open_circuits_count} / ${formatCount(data.router.circuit_trips)}`}
            />
          </div>

          <Panel className="min-w-0" data-testid="runtime-error-attribution">
            <PanelHeader
              title={ta("runtimeErrorAttributionTitle")}
              subtitle={ta("runtimeErrorAttributionSubtitle")}
            />
            <div className="grid grid-cols-1 gap-3 px-5 pt-2 pb-5 sm:grid-cols-2 lg:grid-cols-3">
              {errorCards.map((card) => {
                const body = (
                  <div className="flex h-full flex-col justify-between gap-2 text-left">
                    <div className="flex items-center justify-between gap-2">
                      <span className="truncate text-[13px] font-medium text-fg-2">{card.label}</span>
                      <Badge tone={card.tone}>{formatCount(card.value)}</Badge>
                    </div>
                    <div className="flex items-center justify-between gap-2 text-[12px] text-fg-2 tabular-nums">
                      <span className="truncate">{card.meta}</span>
                      {card.onClick ? <ArrowUpRight className="h-3.5 w-3.5 shrink-0 text-primary" /> : null}
                    </div>
                  </div>
                );
                if (card.onClick) {
                  return (
                    <button
                      key={card.id}
                      type="button"
                      data-testid={`runtime-err-card-${card.id}`}
                      onClick={card.onClick}
                      className="min-w-0 cursor-pointer rounded-lg border border-border bg-surface p-3.5 transition-colors hover:border-primary/50 hover:bg-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary"
                    >
                      {body}
                    </button>
                  );
                }
                return (
                  <div
                    key={card.id}
                    data-testid={`runtime-err-card-${card.id}`}
                    className="min-w-0 rounded-lg border border-border bg-surface p-3.5"
                  >
                    {body}
                  </div>
                );
              })}
            </div>
          </Panel>

          <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
            <Panel className="min-w-0">
              <PanelHeader
                title={ta("runtimeTrendTrafficTitle")}
                subtitle={ta("runtimeTrendTrafficSubtitle")}
              />
              <div className="px-5 pt-2 pb-5">
                <InteractiveTrendChart
                  labels={labels}
                  series={trafficSeries}
                  height={210}
                  allowModeSwitch={false}
                  emptyMessage={ta("telemetryEmptyData")}
                />
              </div>
            </Panel>

            <Panel className="min-w-0">
              <PanelHeader
                title={ta("runtimeTrendLatencyTitle")}
                subtitle={ta("runtimeTrendLatencySubtitle")}
              />
              <div className="px-5 pt-2 pb-5">
                <InteractiveTrendChart
                  labels={labels}
                  series={latencySeries}
                  height={210}
                  allowModeSwitch={false}
                  emptyMessage={ta("telemetryEmptyData")}
                />
              </div>
            </Panel>
          </div>

          <RuntimeOpsPanels data={data} ta={ta} onOpenLogs={onOpenLogs} />
        </div>
      ) : null}
    </div>
  );
}
