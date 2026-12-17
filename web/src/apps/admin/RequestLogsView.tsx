import { RefreshCw } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  Button,
  DataTable,
  MetricStrip,
  Pagination,
  Panel,
  SkeletonBar,
} from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { formatUsageDuration } from "@/lib/usage-trend";
import { AdminPageHeader } from "./AdminPageHeader";
import { useStableAdminText } from "./adminStableText";
import { RequestDetailDrawer } from "./RequestDetailDrawer";
import { RequestLogsFilters } from "./RequestLogsFilters";
import { buildRequestLogColumns } from "./requestLogColumns";
import {
  hasRangeSelection,
  initialLogsRange,
  logsTimeQuery,
  type LogsRangeState,
} from "./requestLogsTime";
import type { LogsDrilldown } from "./telemetry";
import type { AdminUsageResponse } from "./types";

export function RequestLogsView({ preset }: { preset?: LogsDrilldown | null } = {}) {
  const ta = useStableAdminText();
  const requestSeq = useRef(0);
  const [range, setRange] = useState<LogsRangeState>(() => initialLogsRange(preset));
  const [userId, setUserId] = useState(preset?.userId ?? "");
  const [modelId, setModelId] = useState(preset?.modelId ?? "");
  const [providerId, setProviderId] = useState("");
  const [status, setStatus] = useState("all");
  const [errorCode, setErrorCode] = useState("");
  const [offset, setOffset] = useState(0);
  const [limit, setLimit] = useState(50);
  const [currency, setCurrency] = useState("");
  const [data, setData] = useState<AdminUsageResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [errMsg, setErrMsg] = useState("");
  const [selectedId, setSelectedId] = useState<string | null>(null);

  useEffect(() => {
    apiRequest<{ settings: { base_currency: string } }>("/api/v1/admin/settings")
      .then((res) => setCurrency(res.settings?.base_currency || ""))
      .catch(() => undefined);
  }, []);

  const load = useCallback(async () => {
    const reqId = ++requestSeq.current;
    const { query: timeQuery, invalid } = logsTimeQuery(range);
    if (invalid) {
      setLoading(false);
      setErrMsg(ta("logsInvalidDateRange"));
      return;
    }
    setLoading(true);
    setErrMsg("");
    try {
      const params = new URLSearchParams({
        limit: String(limit),
        offset: String(offset),
      });
      if (timeQuery.from) params.set("from", timeQuery.from);
      if (timeQuery.to) params.set("to", timeQuery.to);
      if (timeQuery.until) params.set("until", timeQuery.until);
      if (timeQuery.days) params.set("days", timeQuery.days);
      if (userId.trim()) params.set("user_id", userId.trim());
      if (modelId.trim()) params.set("model_id", modelId.trim());
      if (providerId.trim()) params.set("provider_id", providerId.trim());
      if (status !== "all") params.set("status", status);
      if (errorCode.trim()) params.set("error_code", errorCode.trim());
      const res = await apiRequest<AdminUsageResponse>(`/api/v1/admin/usage?${params.toString()}`);
      if (reqId !== requestSeq.current) return;
      setData(res);
    } catch (err) {
      if (reqId !== requestSeq.current) return;
      setErrMsg(err instanceof ApiError ? err.message : ta("logsLoadFailed"));
    } finally {
      if (reqId === requestSeq.current) setLoading(false);
    }
  }, [range, userId, modelId, providerId, status, errorCode, offset, limit, ta]);

  useEffect(() => {
    void load();
  }, [load]);

  function applyFilter<T>(setter: (value: T) => void, value: T) {
    setter(value);
    setOffset(0);
  }

  function updateRange(patch: Partial<LogsRangeState>) {
    setRange((prev) => {
      const next = { ...prev, ...patch };
      if (
        "dateFrom" in patch ||
        "dateTo" in patch ||
        "timeFrom" in patch ||
        "timeTo" in patch
      ) {
        delete next.exactFrom;
        delete next.exactUntil;
      }
      return next;
    });
    setOffset(0);
  }

  function applyDays(d: number) {
    setRange({ days: d, dateFrom: "", dateTo: "", timeFrom: "", timeTo: "" });
    setOffset(0);
  }

  function clearRange() {
    setRange((prev) => ({
      days: prev.days,
      dateFrom: "",
      dateTo: "",
      timeFrom: "",
      timeTo: "",
    }));
    setOffset(0);
  }

  function resetFilters() {
    setRange({ days: 7, dateFrom: "", dateTo: "", timeFrom: "", timeTo: "" });
    setUserId("");
    setModelId("");
    setProviderId("");
    setStatus("all");
    setErrorCode("");
    setOffset(0);
  }

  const summary = data?.summary;
  const hasActiveFilters =
    range.days !== 7 ||
    hasRangeSelection(range) ||
    status !== "all" ||
    userId.trim() !== "" ||
    modelId.trim() !== "" ||
    providerId.trim() !== "" ||
    errorCode.trim() !== "";
  const columns = buildRequestLogColumns({ ta, currency });
  const avgDuration =
    summary?.avg_duration_ms && Number(summary.avg_duration_ms) > 0
      ? formatUsageDuration(Number(summary.avg_duration_ms))
      : "--";

  return (
    <div data-testid="admin-request-logs" className="mx-5 mt-4 mb-6 min-w-0">
      <Panel
        data-testid="logs-query-workspace"
        style={{ borderRadius: "var(--border-radius-medium)" }}
        className="min-w-0 overflow-hidden"
      >
        <div className="px-4">
          <AdminPageHeader
            section="logs"
            actions={
              <Button variant="secondary" loading={loading} onClick={() => void load()}>
                <RefreshCw className="h-3.5 w-3.5" />
                <span>{ta("refresh")}</span>
              </Button>
            }
          />
        </div>

        {errMsg ? (
          <div className="px-4 pb-3">
            <div
              role="alert"
              className="rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6"
            >
              <span className="break-words">{errMsg}</span>
            </div>
          </div>
        ) : null}

        <div className="space-y-4 px-4 pb-4">
          <MetricStrip
            compact
            framed={false}
            className="grid-cols-2 p-0 sm:grid-cols-2 md:grid md:grid-cols-2 lg:grid-cols-3 xl:grid-cols-5 [&>*:nth-child(3)]:col-span-2 sm:[&>*:nth-child(3)]:col-span-1"
            items={[
              { label: ta("logsRequests"), value: (summary?.requests ?? 0).toLocaleString() },
              {
                label: ta("logsErrors"),
                value: (summary?.errors ?? 0).toLocaleString(),
                tone: (summary?.errors ?? 0) > 0 ? "warning" : "default",
              },
              {
                label: ta("logsTokens"),
                value: `${(summary?.input_tokens ?? 0).toLocaleString()} / ${(summary?.output_tokens ?? 0).toLocaleString()}`,
              },
              {
                label: ta("logsCharge"),
                value: formatMicroAmount(summary?.charge_micro ?? 0, currency),
                tone: "accent",
              },
              {
                label: ta("logsAvgTotalDuration"),
                value: avgDuration,
              },
            ]}
          />

          <RequestLogsFilters
            ta={ta}
            range={range}
            onDays={applyDays}
            onDateFrom={(value) => updateRange({ dateFrom: value })}
            onDateTo={(value) => updateRange({ dateTo: value })}
            onTimeFrom={(value) => updateRange({ timeFrom: value })}
            onTimeTo={(value) => updateRange({ timeTo: value })}
            onClearRange={clearRange}
            status={status}
            onStatusChange={(value) => applyFilter(setStatus, value)}
            userId={userId}
            onUserIdChange={(value) => applyFilter(setUserId, value)}
            modelId={modelId}
            onModelIdChange={(value) => applyFilter(setModelId, value)}
            providerId={providerId}
            onProviderIdChange={(value) => applyFilter(setProviderId, value)}
            errorCode={errorCode}
            onErrorCodeChange={(value) => applyFilter(setErrorCode, value)}
          />
        </div>

        <div role="separator" aria-hidden="true" className="border-t border-arco-border-2" />

        <section aria-label={ta("logsTableTitle")} className="min-w-0">
          {loading && !data ? (
            <div className="space-y-3 p-4">
              <SkeletonBar className="h-8 w-1/3" />
              <SkeletonBar className="h-40 w-full" />
            </div>
          ) : (
            <DataTable
              columns={columns}
              rows={data?.data ?? []}
              rowKey={(r) => r.request_id}
              selectedKey={selectedId ?? undefined}
              onRowSelect={(row) => setSelectedId(row.request_id)}
              emptyMessage={ta("logsEmpty")}
              enableColumnToggle
              pageSize={limit}
              pageSizeOptions={[20, 50, 100]}
              onPageSizeChange={(size) => {
                setLimit(size);
                setOffset(0);
              }}
              onResetFilters={resetFilters}
              hasActiveFilters={hasActiveFilters}
              toolbarRight={
                <span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-[12px] text-arco-text-3">
                  <span>
                    <span className="font-mono tabular-nums">{(data?.total ?? 0).toLocaleString()}</span>{" "}
                    {ta("logsRecordsHint")}
                  </span>
                  <span>{ta("tableSortScopeHint")}</span>
                </span>
              }
              framed={false}
            />
          )}
          <Pagination
            page={Math.floor(offset / limit) + 1}
            pageSize={limit}
            total={data?.total ?? 0}
            onPageChange={(p) => setOffset((p - 1) * limit)}
          />
        </section>
      </Panel>

      <RequestDetailDrawer
        requestId={selectedId}
        currency={currency}
        onClose={() => setSelectedId(null)}
      />
    </div>
  );
}
