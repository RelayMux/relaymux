import { useCallback, useEffect, useRef, useState } from "react";
import {
  Alert,
  DataTable,
  MetricStrip,
  Pagination,
  Progress,
  SkeletonBar,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useReferenceMoney } from "@/lib/display-currency-context";
import { formatUsageDuration } from "@/lib/usage-trend";
import { useStableAdminText } from "./adminStableText";
import { sourceLabels } from "./requestLogFormat";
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
  const referenceMoney = useReferenceMoney();
  const requestSeq = useRef(0);
  const [range, setRange] = useState<LogsRangeState>(() => initialLogsRange(preset));
  const [userId, setUserId] = useState(preset?.userId ?? "");
  const [modelId, setModelId] = useState(preset?.modelId ?? "");
  const [providerId, setProviderId] = useState(preset?.providerId ?? "");
  const [source, setSource] = useState("all");
  const [status, setStatus] = useState(preset?.status ?? "all");
  const [errorCode, setErrorCode] = useState(preset?.errorCode ?? "");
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
      if (source !== "all") params.set("session_source", source);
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
  }, [range, userId, modelId, providerId, source, status, errorCode, offset, limit, ta]);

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
    setSource("all");
    setStatus("all");
    setErrorCode("");
    setOffset(0);
  }

  const summary = data?.summary;
  const hasActiveFilters =
    range.days !== 7 ||
    hasRangeSelection(range) ||
    source !== "all" ||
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
    <div data-testid="admin-request-logs" className="min-w-0 space-y-6 px-6 pt-3 pb-6">
      <div data-testid="logs-query-workspace" className="min-w-0 space-y-6">
        <h1 className="text-xl font-bold tracking-(--tracking-display) text-fg">
          {ta("requestLogs")}
        </h1>

        {errMsg ? <Alert type="error" content={errMsg} /> : null}

        <RequestLogsFilters
          ta={ta}
          range={range}
          onDays={applyDays}
          onDateFrom={(value) => updateRange({ dateFrom: value })}
          onDateTo={(value) => updateRange({ dateTo: value })}
          onTimeFrom={(value) => updateRange({ timeFrom: value })}
          onTimeTo={(value) => updateRange({ timeTo: value })}
          onClearRange={clearRange}
          source={source}
          onSourceChange={(value) => applyFilter(setSource, value)}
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
          loading={loading}
          hasActiveFilters={hasActiveFilters}
          onRefresh={() => void load()}
          onReset={resetFilters}
        />

        <div className="rounded-xl bg-surface px-5 py-3.5">
          <MetricStrip
            compact
            framed={false}
            className="p-0"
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
                value: referenceMoney(summary?.charge_micro ?? 0, currency),
              },
              {
                label: ta("logsAvgTotalDuration"),
                value: avgDuration,
              },
            ]}
          />
          {summary?.by_session_source?.length ? (
            <section className="mt-3 border-t border-border pt-3" data-testid="logs-session-rates">
              <h2 className="text-[13px] font-medium">{ta("logsSessionRates")}</h2>
              <div className="mt-2 grid gap-x-6 gap-y-3 sm:grid-cols-2 xl:grid-cols-4">
                {summary.by_session_source.map((group) => {
                  const label = ta(sourceLabels[group.session_source]);
                  const rate = group.cache_hit_bps / 100;
                  return (
                    <div key={group.session_source} className="min-w-0 space-y-1.5 text-xs">
                      <div className="flex justify-between gap-2">
                        <span>{label} · {group.requests.toLocaleString()} {ta("logsRequests")}</span>
                        <span className="tabular-mono">{rate.toFixed(2)}%</span>
                      </div>
                      <Progress percent={rate} aria-label={label} size="small" showText={false} />
                      <p className="text-fg-2 tabular-nums">
                        {ta("logsSessionTokens")} · {group.input_tokens.toLocaleString()} / {group.cached_input_tokens.toLocaleString()}
                      </p>
                    </div>
                  );
                })}
              </div>
            </section>
          ) : null}
        </div>

        <section
          aria-label={ta("logsTableTitle")}
          className="min-w-0 overflow-hidden rounded-xl border border-border bg-card"
        >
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
              toolbarRight={
                <span className="text-[12px] text-fg-2">
                  <span className="font-medium tabular-nums text-fg-2">
                    {(data?.total ?? 0).toLocaleString()}
                  </span>{" "}
                  {ta("logsRequests")}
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
      </div>

      <RequestDetailDrawer
        requestId={selectedId}
        currency={currency}
        onClose={() => setSelectedId(null)}
      />
    </div>
  );
}
