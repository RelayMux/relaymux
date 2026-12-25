import { useReferenceMoney } from "@/lib/display-currency-context";
import { Download, RefreshCw } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { UsageTrendCharts } from "@/components/charts/UsageTrendCharts";
import {
  Button,
  DataTable,
  MetricStrip,
  Pagination,
  Panel,
  PanelHeader,
  SkeletonBar,
} from "@/components/ui";
import { PageHeader } from "@/components/ui/pro-layout";
import { useI18n } from "@/i18n";
import { usePortalUsageText } from "@/i18n/portal-usage";
import { useSurfaceText } from "@/i18n/surface";
import { ApiError, apiRequest } from "@/lib/api";
import {
  rollingUsageWindow,
  usageWindowQuery,
  type UsageBucket,
  type UsageTrend,
  type UsageWindow,
} from "@/lib/usage-trend";
import { buildPortalUsageColumns } from "./PortalUsageColumns";
import { PortalUsageDrawer } from "./PortalUsageDrawer";
import { PortalUsageFilters } from "./PortalUsageFilters";
import {
  buildPortalUsageLogsParams,
  csvTimestampSuffix,
  dateOnlyBucket,
  dateOnlyWindowBounds,
  exportPortalUsageCsv,
  formatUtcRange,
  isDefaultPortalUsageWindow,
  usageWindowPresetDays,
  type PortalUsageBucketRange,
} from "./PortalUsageUtils";
import { TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
import type { PortalApiKey, PortalUsageResponse, PortalUsageRow } from "./types";

function defaultWindow(): UsageWindow {
  return rollingUsageWindow(1, "hour");
}

function trendQueryKey(
  usageWindow: UsageWindow,
  modelFilter: string,
  apiKeyId: string,
  status: string,
): string {
  return [
    usageWindow.from,
    usageWindow.until,
    usageWindow.bucket,
    modelFilter,
    apiKeyId,
    status,
  ].join("|");
}

export function PortalUsageSection({
  currency,
  keys,
}: {
  currency: string;
  keys: PortalApiKey[];
}) {
  const { t } = useI18n();
  const referenceMoney = useReferenceMoney();
  const tu = usePortalUsageText();
  const tx = useSurfaceText();
  const [usageWindow, setUsageWindow] = useState<UsageWindow>(defaultWindow);
  const [windowDirty, setWindowDirty] = useState(false);
  const [dateFrom, setDateFrom] = useState("");
  const [dateTo, setDateTo] = useState("");
  const [model, setModel] = useState("");
  const [apiKeyId, setApiKeyId] = useState("");
  const [status, setStatus] = useState("all");
  const [selectedBucket, setSelectedBucket] = useState<PortalUsageBucketRange | null>(null);
  const [limit, setLimit] = useState(50);
  const [offset, setOffset] = useState(0);
  const [data, setData] = useState<PortalUsageResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [errorMsg, setErrorMsg] = useState("");
  const [trend, setTrend] = useState<UsageTrend | null>(null);
  const [trendLoading, setTrendLoading] = useState(true);
  const [trendError, setTrendError] = useState("");
  const [trendLoadedKey, setTrendLoadedKey] = useState("");
  const [selected, setSelected] = useState<PortalUsageRow | null>(null);
  const logsSeq = useRef(0);
  const trendSeq = useRef(0);

  const modelFilter = model.trim();
  const windowError =
    dateFrom && dateTo && dateFrom > dateTo ? t("portal.usageInvalidDateRange") : "";
  const activeTrendKey = trendQueryKey(usageWindow, modelFilter, apiKeyId, status);
  const trendCurrent =
    !trendLoading &&
    !windowError &&
    !trendError &&
    trend !== null &&
    trendLoadedKey === activeTrendKey;
  const trendPending =
    trendLoading ||
    (trend !== null && !trendCurrent && !trendError && !windowError);
  const displayError = windowError || errorMsg || trendError;
  const hasActiveFilters =
    windowDirty ||
    dateFrom !== "" ||
    dateTo !== "" ||
    modelFilter !== "" ||
    apiKeyId !== "" ||
    status !== "all" ||
    selectedBucket !== null;

  const loadLogs = useCallback(async () => {
    if (windowError) {
      logsSeq.current += 1;
      setLoading(false);
      setErrorMsg("");
      return;
    }
    const seq = ++logsSeq.current;
    setLoading(true);
    setErrorMsg("");
    try {
      const params = buildPortalUsageLogsParams({
        window: usageWindow,
        bucketRange: selectedBucket,
        dateFrom,
        dateTo,
        model: modelFilter,
        apiKeyId,
        status,
        limit,
        offset,
      });
      const res = await apiRequest<PortalUsageResponse>(
        `/api/v1/portal/usage?${params.toString()}`,
      );
      if (seq !== logsSeq.current) return;
      setData(res);
    } catch (err) {
      if (seq !== logsSeq.current) return;
      setErrorMsg(err instanceof ApiError ? err.message : t("portal.loadingFailed"));
    } finally {
      if (seq === logsSeq.current) setLoading(false);
    }
  }, [
    apiKeyId,
    dateFrom,
    dateTo,
    limit,
    modelFilter,
    offset,
    selectedBucket,
    status,
    t,
    usageWindow,
    windowError,
  ]);

  const loadTrend = useCallback(async () => {
    if (windowError) {
      trendSeq.current += 1;
      setTrendLoading(false);
      setTrendError("");
      return;
    }
    const seq = ++trendSeq.current;
    setTrendLoading(true);
    setTrendError("");
    const requestKey = trendQueryKey(usageWindow, modelFilter, apiKeyId, status);
    try {
      const params = usageWindowQuery(usageWindow);
      if (modelFilter) params.set("model", modelFilter);
      if (apiKeyId) params.set("api_key_id", apiKeyId);
      if (status !== "all") params.set("status", status);
      const res = await apiRequest<UsageTrend>(
        `/api/v1/portal/usage/trend?${params.toString()}`,
      );
      if (seq !== trendSeq.current) return;
      setTrend(res);
      setTrendLoadedKey(requestKey);
    } catch (err) {
      if (seq !== trendSeq.current) return;
      setTrendError(
        err instanceof ApiError ? err.message : tu("portalUsage.trendLoadFailed"),
      );
      setTrendLoadedKey("");
    } finally {
      if (seq === trendSeq.current) setTrendLoading(false);
    }
  }, [apiKeyId, modelFilter, status, tu, usageWindow, windowError]);

  useEffect(() => {
    void loadLogs();
  }, [loadLogs]);

  useEffect(() => {
    void loadTrend();
  }, [loadTrend]);

  function applyWindow(next: UsageWindow) {
    const keepDates =
      (dateFrom !== "" || dateTo !== "") &&
      next.from === usageWindow.from &&
      next.until === usageWindow.until &&
      next.bucket !== usageWindow.bucket;
    if (!keepDates) {
      setDateFrom("");
      setDateTo("");
    }
    setUsageWindow(next);
    setSelectedBucket(null);
    setOffset(0);
    setWindowDirty(keepDates || !isDefaultPortalUsageWindow(next));
  }

  function applyDateOnly(nextFrom: string, nextTo: string) {
    setDateFrom(nextFrom);
    setDateTo(nextTo);
    setSelectedBucket(null);
    setOffset(0);
    if (!nextFrom && !nextTo) {
      setUsageWindow(defaultWindow());
      setWindowDirty(false);
      return;
    }
    setWindowDirty(true);
    if (nextFrom && nextTo && nextFrom > nextTo) return;
    const bounds = dateOnlyWindowBounds(nextFrom, nextTo);
    if (!bounds) return;
    setUsageWindow({ ...bounds, bucket: dateOnlyBucket(bounds) });
  }

  function applyFilter<T>(setter: (value: T) => void, value: T) {
    setter(value);
    setOffset(0);
  }

  function handleSelectBucket(bucket: UsageBucket) {
    if (!trendCurrent || !trend) return;
    const loadedBucket = trend.buckets.find(
      (item) => item.start === bucket.start && item.end === bucket.end,
    );
    if (!loadedBucket) return;
    setSelectedBucket({ start: loadedBucket.start, end: loadedBucket.end });
    setOffset(0);
  }

  function clearBucket() {
    setSelectedBucket(null);
    setOffset(0);
  }

  function resetFilters() {
    setUsageWindow(defaultWindow());
    setWindowDirty(false);
    setDateFrom("");
    setDateTo("");
    setModel("");
    setApiKeyId("");
    setStatus("all");
    setSelectedBucket(null);
    setOffset(0);
    setSelected(null);
  }

  function handlePageSizeChange(size: number) {
    setLimit(size);
    setOffset(0);
    setSelected(null);
  }

  function refreshAll() {
    const presetDays = usageWindowPresetDays(usageWindow);
    const canRecalcRolling =
      presetDays !== null &&
      dateFrom === "" &&
      dateTo === "" &&
      selectedBucket === null;
    if (canRecalcRolling) {
      const next = rollingUsageWindow(presetDays, usageWindow.bucket);
      if (next.from !== usageWindow.from || next.until !== usageWindow.until) {
        setUsageWindow(next);
        setWindowDirty(!isDefaultPortalUsageWindow(next));
        setOffset(0);
        return;
      }
    }
    void loadLogs();
    void loadTrend();
  }

  function exportCsv() {
    const filename = selectedBucket
      ? `portal-usage-${csvTimestampSuffix(selectedBucket.start)}-to-${csvTimestampSuffix(selectedBucket.end)}.csv`
      : dateFrom || dateTo
        ? `portal-usage-${dateFrom || "start"}-to-${dateTo || "today"}.csv`
        : `portal-usage-${usageWindow.from.slice(0, 10)}-to-${usageWindow.until.slice(0, 10)}-${usageWindow.bucket}.csv`;
    exportPortalUsageCsv(data?.data ?? [], filename);
  }

  const columns = buildPortalUsageColumns({ t, tu, tx, currency, referenceMoney });
  const summary = data?.summary;

  return (
    <div
      data-testid="portal-usage-section"
      aria-busy={loading || trendLoading}
      className="space-y-4"
    >
      <PageHeader
        title={t("portal.usageLedger")}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="secondary"
              loading={loading || trendLoading}
              onClick={refreshAll}
            >
              {loading || trendLoading ? null : <RefreshCw className="h-3.5 w-3.5" />}
              <span>{t("portal.refresh")}</span>
            </Button>
            <Button variant="secondary" onClick={exportCsv} data-testid="portal-usage-export">
              <Download className="h-3.5 w-3.5" />
              <span>{t("portal.usageExportCsv")}</span>
            </Button>
          </div>
        }
      />

      {displayError ? (
        <div
          role="alert"
          className="rounded-md border border-negative/20 bg-negative-bg px-3.5 py-2.5 text-[14px] text-negative-fg"
        >
          {displayError}
        </div>
      ) : null}

      <MetricStrip
        items={[
          { label: t("portal.usageRequests"), value: (summary?.requests ?? 0).toLocaleString() },
          {
            label: t("portal.usageErrorsMetric"),
            value: (summary?.errors ?? 0).toLocaleString(),
            tone: (summary?.errors ?? 0) > 0 ? "warning" : "default",
          },
          {
            label: t("portal.usageTokens"),
            value: `${(summary?.input_tokens ?? 0).toLocaleString()} / ${(summary?.output_tokens ?? 0).toLocaleString()}`,
          },
          {
            label: t("portal.usageCharge"),
            value: referenceMoney(summary?.charge_micro ?? 0, currency),
            tone: "accent",
          },
        ]}
      />

      <PortalUsageFilters
        usageWindow={usageWindow}
        onWindowChange={applyWindow}
        dateFrom={dateFrom}
        dateTo={dateTo}
        onDateOnlyChange={applyDateOnly}
        model={model}
        onModelChange={(value) => applyFilter(setModel, value)}
        status={status}
        onStatusChange={(value) => applyFilter(setStatus, value)}
        apiKeyId={apiKeyId}
        onApiKeyChange={(value) => applyFilter(setApiKeyId, value)}
        keys={keys}
      />

      {trendPending ? (
        <Panel bodyPadding="default">
          <div className="space-y-3">
            <SkeletonBar className="h-5 w-40" />
            <SkeletonBar className="h-56 w-full" />
          </div>
        </Panel>
      ) : trendCurrent && trend ? (
        <Panel className="min-w-0">
          <PanelHeader
            title={tu("portalUsage.trendTitle")}
            subtitle={tu("portalUsage.trendSubtitle")}
          />
          <div className="p-4">
            <UsageTrendCharts
              trend={trend}
              onSelectBucket={trendCurrent ? handleSelectBucket : undefined}
              currency={currency}
            />
          </div>
        </Panel>
      ) : null}

      {selectedBucket ? (
        <div
          data-testid="portal-usage-bucket-range"
          className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-primary-border bg-primary-soft px-3.5 py-2.5"
        >
          <div className="min-w-0">
            <div className="text-[12px] font-medium text-primary">
              {tu("portalUsage.bucketActive")}
            </div>
            <div className="mt-0.5 text-[12px] text-fg-2 tabular-mono">
              {formatUtcRange(selectedBucket.start, selectedBucket.end)}
            </div>
          </div>
          <Button
            size="sm"
            variant="secondary"
            data-testid="portal-usage-bucket-clear"
            onClick={clearBucket}
          >
            {tu("portalUsage.bucketClear")}
          </Button>
        </div>
      ) : null}

      <Panel bodyPadding="none" className="min-w-0 overflow-hidden">
        {loading && !data ? (
          <div className="p-4">
            <SkeletonBar className="h-40 w-full" />
          </div>
        ) : (
          <DataTable
            columns={columns}
            rows={data?.data ?? []}
            rowKey={(r) => r.request_id}
            selectedKey={selected?.request_id}
            onRowSelect={(row) => setSelected(row)}
            emptyMessage={t("portal.noUsage")}
            framed={false}
            enableColumnToggle
            pageSize={limit}
            pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
            onPageSizeChange={handlePageSizeChange}
            onResetFilters={resetFilters}
            hasActiveFilters={hasActiveFilters}
            toolbarRight={
              <span className="flex flex-wrap items-center gap-3 text-[12px] text-fg-3">
                <span>{tx("surface.sortCurrentPage")}</span>
                <span>
                  <span className="tabular-mono">{(data?.total ?? 0).toLocaleString()}</span>{" "}
                  {t("portal.records")}
                </span>
              </span>
            }
          />
        )}
        <Pagination
          page={Math.floor(offset / limit) + 1}
          pageSize={limit}
          total={data?.total ?? 0}
          onPageChange={(p) => setOffset((p - 1) * limit)}
        />
      </Panel>

      <PortalUsageDrawer row={selected} currency={currency} onClose={() => setSelected(null)} />
    </div>
  );
}
