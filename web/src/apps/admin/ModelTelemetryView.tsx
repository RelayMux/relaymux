import { RefreshCw } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { HorizontalRankChart, type RankChartItem } from "@/components/charts";
import { UsageTrendCharts } from "@/components/charts/UsageTrendCharts";
import { Button, Panel, PanelHeader, SkeletonBar } from "@/components/ui";
import { UsageTimeFilter } from "@/components/ui/usage-time-filter";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import {
  rollingUsageWindow,
  usageWindowQuery,
  type UsageBucket,
  type UsageWindow,
} from "@/lib/usage-trend";
import { AdminPageHeader } from "./AdminPageHeader";
import { useStableAdminText } from "./adminStableText";
import { ModelTelemetrySummary } from "./ModelTelemetrySummary";
import {
  formatCount,
  formatDecimal,
  telemetryDrilldown,
  type AdminModelTelemetry,
  type LogsDrilldownInput,
} from "./telemetry";

const TELEMETRY_PRESETS = [1, 7, 30, 90];

export function ModelTelemetryView({
  onOpenLogs,
}: {
  onOpenLogs: (drilldown: LogsDrilldownInput) => void;
}) {
  const ta = useStableAdminText();
  const requestSeq = useRef(0);
  const [usageWindow, setUsageWindow] = useState<UsageWindow>(() =>
    rollingUsageWindow(1, "hour"),
  );
  const [currency, setCurrency] = useState("");
  const [data, setData] = useState<AdminModelTelemetry | null>(null);
  const [loading, setLoading] = useState(true);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    apiRequest<{ settings: { base_currency: string } }>("/api/v1/admin/settings")
      .then((res) => setCurrency(res.settings?.base_currency || ""))
      .catch(() => undefined);
  }, []);

  const load = useCallback(async () => {
    const reqId = ++requestSeq.current;
    setLoading(true);
    setErrMsg("");
    try {
      const query = usageWindowQuery(usageWindow).toString();
      const res = await apiRequest<AdminModelTelemetry>(
        `/api/v1/admin/analytics/models?${query}`,
      );
      if (reqId !== requestSeq.current) return;
      setData(res);
    } catch (err) {
      if (reqId !== requestSeq.current) return;
      setErrMsg(err instanceof ApiError ? err.message : ta("telemetryLoadFailed"));
    } finally {
      if (reqId === requestSeq.current) setLoading(false);
    }
  }, [usageWindow, ta]);

  useEffect(() => {
    void load();
  }, [load]);

  function applyWindow(next: UsageWindow) {
    setLoading(true);
    setErrMsg("");
    setUsageWindow(next);
  }

  function refresh() {
    const presetDays = usageWindow.presetDays;
    if (typeof presetDays === "number" && Number.isFinite(presetDays) && presetDays >= 1) {
      setLoading(true);
      setErrMsg("");
      setUsageWindow(rollingUsageWindow(presetDays, usageWindow.bucket));
      return;
    }
    void load();
  }

  const trend = data?.trend;
  const drilldownRange =
    trend && !loading && !errMsg
      ? { from: trend.from, until: trend.until }
      : null;
  const drilldownBucket = trend?.bucket;

  const topModels = data?.top_models ?? [];
  const topUsers = data?.top_users ?? [];
  const modelItems: RankChartItem[] = topModels.map((row) => ({
    id: row.model_id,
    label: row.model_id,
    value: row.requests,
    formattedValue: formatCount(row.requests),
    meta: (
      <span className="truncate">
        {ta("telemetryRankTokens").replace("{count}", formatCount(row.tokens))} ·{" "}
        {formatMicroAmount(row.charge_micro, currency)} ·{" "}
        {ta("telemetryRankSuccess").replace("{pct}", formatDecimal(row.success_rate_bps / 100))}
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

  function openBucket(bucket: UsageBucket) {
    onOpenLogs(
      telemetryDrilldown(
        { from: bucket.start, until: bucket.end },
        drilldownBucket ? { bucket: drilldownBucket } : {},
      ),
    );
  }

  return (
    <div
      data-testid="admin-model-telemetry"
      aria-busy={loading}
      className="mx-auto w-full max-w-[1320px] space-y-6 p-4 md:p-6"
    >
      <AdminPageHeader
        section="telemetry"
        actions={
          <Button variant="secondary" loading={loading} onClick={refresh}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{ta("refresh")}</span>
          </Button>
        }
      />

      {errMsg ? (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-2 rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6"
        >
          <span className="min-w-0 break-words">{errMsg}</span>
          <Button size="sm" variant="secondary" onClick={refresh}>
            {ta("refresh")}
          </Button>
        </div>
      ) : null}

      <Panel className="min-w-0 p-3 md:p-4">
        <UsageTimeFilter
          value={usageWindow}
          onChange={applyWindow}
          prefix="telemetry"
          daysOptions={TELEMETRY_PRESETS}
        />
      </Panel>

      {!data && loading ? (
        <Panel className="p-5">
          <div className="space-y-3">
            <SkeletonBar className="h-6 w-1/3" />
            <SkeletonBar className="h-24 w-full" />
            <SkeletonBar className="h-48 w-full" />
          </div>
        </Panel>
      ) : null}

      {data ? (
        <div
          className={
            loading
              ? "pointer-events-none space-y-6 opacity-60 transition-opacity"
              : "space-y-6 transition-opacity"
          }
        >
          <ModelTelemetrySummary data={data} ta={ta} />

          {trend ? (
            <Panel className="min-w-0 p-4 md:p-5">
              <UsageTrendCharts
                trend={trend}
                onSelectBucket={drilldownRange ? openBucket : undefined}
                currency={currency}
              />
            </Panel>
          ) : (
            <Panel className="min-w-0 p-4 md:p-5">
              <p className="text-[14px] text-arco-text-2">{ta("telemetryTrendUnavailable")}</p>
            </Panel>
          )}

          <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
            <Panel className="min-w-0">
              <PanelHeader
                title={ta("telemetryTopModelsTitle")}
                subtitle={ta("telemetryTopModelsSubtitle")}
              />
              <div className="p-4 md:p-5">
                <HorizontalRankChart
                  items={modelItems}
                  emptyMessage={ta("telemetryTopModelsEmpty")}
                  onSelect={
                    drilldownRange
                      ? (item) =>
                          onOpenLogs(
                            telemetryDrilldown(drilldownRange, {
                              modelId: item.id,
                              ...(drilldownBucket ? { bucket: drilldownBucket } : {}),
                            }),
                          )
                      : undefined
                  }
                />
              </div>
            </Panel>
            <Panel className="min-w-0">
              <PanelHeader
                title={ta("telemetryTopUsersTitle")}
                subtitle={ta("telemetryTopUsersSubtitle")}
              />
              <div className="p-4 md:p-5">
                <HorizontalRankChart
                  items={userItems}
                  emptyMessage={ta("telemetryTopUsersEmpty")}
                  onSelect={
                    drilldownRange
                      ? (item) =>
                          onOpenLogs(
                            telemetryDrilldown(drilldownRange, {
                              userId: item.id,
                              ...(drilldownBucket ? { bucket: drilldownBucket } : {}),
                            }),
                          )
                      : undefined
                  }
                />
              </div>
            </Panel>
          </div>
        </div>
      ) : null}
    </div>
  );
}
