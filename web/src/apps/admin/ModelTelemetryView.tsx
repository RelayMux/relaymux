import { Activity, RefreshCw } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  HorizontalRankChart,
  InteractiveTrendChart,
  type RankChartItem,
  type TrendSeries,
} from "@/components/charts";
import { Button, Input, MetricStrip, Panel, SkeletonBar } from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { useStableAdminText } from "./adminStableText";
import {
  DEFAULT_TELEMETRY_DAYS,
  TELEMETRY_DAY_PRESETS,
  formatBps,
  formatCount,
  formatDecimal,
  formatLatencyMs,
  successTone,
  telemetryDrilldown,
  telemetryLoadedWindow,
  telemetryQueryString,
  telemetryWindowInvalid,
  type AdminModelTelemetry,
  type LogsDrilldownInput,
  type TelemetryWindow,
} from "./telemetry";

export function ModelTelemetryView({
  onOpenLogs,
}: {
  onOpenLogs: (drilldown: LogsDrilldownInput) => void;
}) {
  const ta = useStableAdminText();
  const requestSeq = useRef(0);
  const [days, setDays] = useState(DEFAULT_TELEMETRY_DAYS);
  const [dateFrom, setDateFrom] = useState("");
  const [dateTo, setDateTo] = useState("");
  const [currency, setCurrency] = useState("");
  const [data, setData] = useState<AdminModelTelemetry | null>(null);
  const [loadedWindow, setLoadedWindow] = useState<TelemetryWindow | null>(null);
  const [loading, setLoading] = useState(true);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    apiRequest<{ settings: { base_currency: string } }>("/api/v1/admin/settings")
      .then((res) => setCurrency(res.settings?.base_currency || ""))
      .catch(() => undefined);
  }, []);

  const load = useCallback(async () => {
    const reqId = ++requestSeq.current;
    const range: TelemetryWindow = { days, from: dateFrom, to: dateTo };
    if (telemetryWindowInvalid(range)) {
      setLoading(false);
      setErrMsg(ta("logsInvalidDateRange"));
      return;
    }
    setLoading(true);
    setErrMsg("");
    try {
      const query = telemetryQueryString(range);
      const res = await apiRequest<AdminModelTelemetry>(
        `/api/v1/admin/analytics/models?${query}`,
      );
      if (reqId !== requestSeq.current) return;
      setData(res);
      setLoadedWindow(telemetryLoadedWindow(res, range));
    } catch (err) {
      if (reqId !== requestSeq.current) return;
      setErrMsg(err instanceof ApiError ? err.message : ta("telemetryLoadFailed"));
    } finally {
      if (reqId === requestSeq.current) setLoading(false);
    }
  }, [days, dateFrom, dateTo, ta]);

  useEffect(() => {
    void load();
  }, [load]);

  function applyPreset(d: number) {
    setDateFrom("");
    setDateTo("");
    setDays(d);
  }

  function clearDateRange() {
    setDateFrom("");
    setDateTo("");
  }

  const drilldownBase = data && loadedWindow && !loading && !errMsg ? loadedWindow : null;
  const daily = data?.daily ?? [];
  const topModels = data?.top_models ?? [];
  const topUsers = data?.top_users ?? [];
  const labels = daily.map((d) => d.day.slice(5));
  const trafficSeries: TrendSeries[] = [
    {
      key: "requests",
      label: ta("telemetryTrendRequests"),
      tone: "accent",
      values: daily.map((d) => d.requests),
    },
    {
      key: "tokens",
      label: ta("telemetryTrendTokens"),
      tone: "healthy",
      values: daily.map((d) => d.tokens),
    },
  ];
  const latencySeries: TrendSeries[] = [
    {
      key: "latency",
      label: ta("telemetryAvgLatencySeries"),
      tone: "accent",
      values: daily.map((d) => d.avg_latency_ms),
    },
    {
      key: "ttft",
      label: ta("telemetryTtftSeries"),
      tone: "warning",
      values: daily.map((d) => d.avg_ttft_ms),
    },
  ];

  const modelItems: RankChartItem[] = topModels.map((row) => ({
    id: row.model_id,
    label: row.model_id,
    value: row.requests,
    formattedValue: formatCount(row.requests),
    meta: (
      <span className="truncate">
        {ta("telemetryRankTokens").replace("{count}", formatCount(row.tokens))} ·{" "}
        {formatMicroAmount(row.charge_micro, currency)} ·{" "}
        {ta("telemetryRankSuccess").replace("{pct}", formatDecimal(row.success_rate_bps / 100))} ·{" "}
        {ta("telemetryRankLatency").replace("{ms}", formatCount(row.avg_latency_ms))}
      </span>
    ),
  }));
  const userItems: RankChartItem[] = topUsers.map((row) => ({
    id: row.user_id,
    label: row.email || row.user_id,
    secondaryLabel: row.email ? row.user_id.slice(0, 10) : undefined,
    value: row.requests,
    formattedValue: formatCount(row.requests),
    meta: (
      <span className="truncate">
        {ta("telemetryRankTokens").replace("{count}", formatCount(row.tokens))} ·{" "}
        {formatMicroAmount(row.charge_micro, currency)}
      </span>
    ),
  }));

  return (
    <div data-testid="admin-model-telemetry" className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader
        section="telemetry"
        actions={
          <Button variant="secondary" onClick={() => void load()}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{ta("refresh")}</span>
          </Button>
        }
      />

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

      <Panel className="p-5">
        <div className="grid grid-cols-1 gap-4 md:grid-cols-[minmax(0,1fr)_190px_190px_auto] md:items-end">
          <div className="flex flex-col gap-1.5">
            <span className="text-[12px] font-medium text-secondary">{ta("telemetryTimeRange")}</span>
            <div className="flex flex-wrap items-center gap-1.5">
              {TELEMETRY_DAY_PRESETS.map((d) => (
                <Button
                  key={d}
                  variant={!dateFrom && !dateTo && days === d ? "primary" : "secondary"}
                  onClick={() => applyPreset(d)}
                >
                  {ta("dayShort").replace("{d}", String(d))}
                </Button>
              ))}
            </div>
          </div>
          <Input
            id="telemetry-date-from"
            type="date"
            label={ta("logsDateFrom")}
            data-testid="telemetry-date-from"
            value={dateFrom}
            onChange={(e) => setDateFrom(e.target.value)}
          />
          <Input
            id="telemetry-date-to"
            type="date"
            label={ta("logsDateTo")}
            data-testid="telemetry-date-to"
            value={dateTo}
            onChange={(e) => setDateTo(e.target.value)}
          />
          <div className="flex items-center gap-2 md:pb-0.5">
            {dateFrom || dateTo ? (
              <Button variant="ghost" onClick={clearDateRange}>
                {ta("logsDateClear")}
              </Button>
            ) : null}
          </div>
        </div>
      </Panel>

      {!data && loading ? (
        <Panel className="space-y-3 p-5">
          <SkeletonBar className="h-6 w-1/3" />
          <SkeletonBar className="h-24 w-full" />
          <SkeletonBar className="h-48 w-full" />
        </Panel>
      ) : null}

      {data ? (
        <>
          <Panel className="p-5">
            <div className="flex items-center gap-2">
              <Activity className="h-4 w-4 text-accent" />
              <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryTrafficTitle")}</h2>
            </div>
            <MetricStrip
              compact
              framed={false}
              className="mt-3"
              items={[
                { label: ta("telemetryTotalRequests"), value: formatCount(data.total_requests), tone: "accent" },
                {
                  label: ta("telemetrySuccessRate"),
                  value: formatBps(data.success_rate_bps),
                  tone: successTone(data.success_rate_bps),
                },
                { label: ta("telemetryAvgRpm"), value: formatDecimal(data.avg_rpm, 2) },
                { label: ta("telemetryAvgTpm"), value: formatDecimal(data.avg_tpm, 2) },
                { label: ta("telemetryAvgTps"), value: formatDecimal(data.avg_tps, 1) },
              ]}
            />
          </Panel>

          <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
            <Panel className="p-5">
              <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryCacheTitle")}</h2>
              <MetricStrip
                compact
                framed={false}
                className="mt-3"
                items={[
                  { label: ta("telemetryTotalTokens"), value: formatCount(data.total_tokens) },
                  { label: ta("telemetryCacheRead"), value: formatCount(data.cache_read_tokens), tone: "healthy" },
                  { label: ta("telemetryCacheWrite"), value: formatCount(data.cache_write_tokens) },
                  {
                    label: ta("telemetryCacheHit"),
                    value: formatBps(data.cache_hit_bps),
                    tone: data.cache_hit_bps > 0 ? "healthy" : "default",
                  },
                ]}
              />
            </Panel>
            <Panel className="p-5">
              <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryLatencyTitle")}</h2>
              <MetricStrip
                compact
                framed={false}
                className="mt-3"
                items={[
                  { label: ta("telemetryAvgLatency"), value: formatLatencyMs(data.avg_latency_ms) },
                  { label: ta("telemetryAvgTtft"), value: formatLatencyMs(data.avg_ttft_ms), tone: "warning" },
                ]}
              />
            </Panel>
          </div>

          <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
            <Panel className="p-5">
              <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryTrendTitle")}</h2>
              <p className="mt-1 text-[14px] leading-5 text-secondary">{ta("telemetryTrendSubtitle")}</p>
              <InteractiveTrendChart
                className="mt-4"
                labels={labels}
                series={trafficSeries}
                height={210}
                emptyMessage={ta("telemetryEmptyData")}
              />
            </Panel>
            <Panel className="p-5">
              <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryLatencyTrendTitle")}</h2>
              <p className="mt-1 text-[14px] leading-5 text-secondary">
                {ta("telemetryLatencyTrendSubtitle")}
              </p>
              <InteractiveTrendChart
                className="mt-4"
                labels={labels}
                series={latencySeries}
                height={210}
                formatValue={(value) => `${Math.round(value)} ms`}
                emptyMessage={ta("telemetryEmptyData")}
              />
            </Panel>
          </div>

          <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
            <Panel className="p-5">
              <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryTopModelsTitle")}</h2>
              <p className="mt-1 text-[14px] leading-5 text-secondary">{ta("telemetryTopModelsSubtitle")}</p>
              <HorizontalRankChart
                className="mt-4"
                items={modelItems}
                emptyMessage={ta("telemetryTopModelsEmpty")}
                onSelect={
                  drilldownBase
                    ? (item) => onOpenLogs(telemetryDrilldown(drilldownBase, { modelId: item.id }))
                    : undefined
                }
              />
            </Panel>
            <Panel className="p-5">
              <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryTopUsersTitle")}</h2>
              <p className="mt-1 text-[14px] leading-5 text-secondary">{ta("telemetryTopUsersSubtitle")}</p>
              <HorizontalRankChart
                className="mt-4"
                items={userItems}
                emptyMessage={ta("telemetryTopUsersEmpty")}
                onSelect={
                  drilldownBase
                    ? (item) => onOpenLogs(telemetryDrilldown(drilldownBase, { userId: item.id }))
                    : undefined
                }
              />
            </Panel>
          </div>
        </>
      ) : null}
    </div>
  );
}
