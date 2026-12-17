import { RefreshCw } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  MetricStrip,
  Pagination,
  Panel,
  PanelHeader,
  SkeletonBar,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { useAdminText } from "./i18n";
import { RequestDetailDrawer } from "./RequestDetailDrawer";
import type { AdminUsageItem, AdminUsageResponse } from "./types";

const PAGE_LIMIT = 50;

export function RequestLogsView() {
  const ta = useAdminText();
  const [days, setDays] = useState(7);
  const [dateFrom, setDateFrom] = useState("");
  const [dateTo, setDateTo] = useState("");
  const [userId, setUserId] = useState("");
  const [modelId, setModelId] = useState("");
  const [providerId, setProviderId] = useState("");
  const [status, setStatus] = useState("all");
  const [errorCode, setErrorCode] = useState("");
  const [offset, setOffset] = useState(0);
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
    if (dateFrom && dateTo && dateFrom > dateTo) {
      setLoading(false);
      setErrMsg(ta("logsInvalidDateRange"));
      return;
    }
    setLoading(true);
    setErrMsg("");
    try {
      const params = new URLSearchParams({
        limit: String(PAGE_LIMIT),
        offset: String(offset),
      });
      if (dateFrom || dateTo) {
        if (dateFrom) params.set("from", dateFrom);
        if (dateTo) params.set("to", dateTo);
      } else {
        params.set("days", String(days));
      }
      if (userId.trim()) params.set("user_id", userId.trim());
      if (modelId.trim()) params.set("model_id", modelId.trim());
      if (providerId.trim()) params.set("provider_id", providerId.trim());
      if (status !== "all") params.set("status", status);
      if (errorCode.trim()) params.set("error_code", errorCode.trim());
      const res = await apiRequest<AdminUsageResponse>(`/api/v1/admin/usage?${params.toString()}`);
      setData(res);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("logsLoadFailed"));
    } finally {
      setLoading(false);
    }
  }, [days, dateFrom, dateTo, userId, modelId, providerId, status, errorCode, offset, ta]);

  useEffect(() => {
    void load();
  }, [load]);

  function applyFilter<T>(setter: (value: T) => void, value: T) {
    setter(value);
    setOffset(0);
  }

  function applyDays(d: number) {
    setDateFrom("");
    setDateTo("");
    applyFilter(setDays, d);
  }

  function clearDateRange() {
    setDateFrom("");
    setDateTo("");
    setOffset(0);
  }

  const summary = data?.summary;
  const columns: ColumnDef<AdminUsageItem>[] = [
    {
      key: "time",
      header: ta("logsColTime"),
      mono: true,
      cell: (r) => new Date(r.created_at).toLocaleString(),
    },
    {
      key: "request",
      header: ta("logsColRequestId"),
      mono: true,
      cell: (r) => <span className="font-medium text-primary">{r.request_id.slice(0, 14)}</span>,
    },
    { key: "model", header: ta("logsColModel"), mono: true, cell: (r) => r.model_id },
    {
      key: "user",
      header: ta("logsColUser"),
      mono: true,
      cell: (r) => <span className="text-[12px] text-secondary">{r.user_id.slice(0, 10)}</span>,
    },
    {
      key: "provider",
      header: ta("logsColProvider"),
      mono: true,
      cell: (r) => <span className="text-[12px] text-secondary">{r.provider_id || "--"}</span>,
    },
    {
      key: "status",
      header: ta("logsColStatus"),
      align: "right",
      cell: (r) => (
        <Badge tone={r.status_code >= 200 && r.status_code < 400 && !r.error_code ? "healthy" : "danger"}>
          {r.status_code}
          {r.error_code ? ` · ${r.error_code}` : ""}
        </Badge>
      ),
    },
    {
      key: "tokens",
      header: ta("logsColTokens"),
      mono: true,
      align: "right",
      cell: (r) => `${r.input_tokens.toLocaleString()} / ${r.output_tokens.toLocaleString()}`,
    },
    {
      key: "charge",
      header: `${ta("logsColCharge")} (${currency || ta("logsBase")})`,
      mono: true,
      align: "right",
      cell: (r) => formatMicroAmount(r.charge_micro, currency),
    },
    {
      key: "duration",
      header: ta("logsColDuration"),
      mono: true,
      align: "right",
      cell: (r) => `${r.duration_ms}ms`,
    },
  ];

  return (
    <div data-testid="admin-request-logs" className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
      <div className="flex flex-wrap items-end justify-between gap-2">
        <div>
          <h1 className="text-[20px] font-semibold tracking-[-0.02em] text-primary">
            {ta("requestLogs")}
          </h1>
          <p className="mt-0.5 text-[12px] text-secondary">{ta("logsSubtitle")}</p>
        </div>
        <Button size="sm" variant="secondary" onClick={() => void load()}>
          <RefreshCw className="h-3.5 w-3.5" />
          <span>{ta("refresh")}</span>
        </Button>
      </div>

      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}

      <MetricStrip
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
          { label: ta("logsCharge"), value: formatMicroAmount(summary?.charge_micro ?? 0, currency), tone: "accent" },
          {
            label: ta("logsAvgDuration"),
            value: `${Number(summary?.avg_duration_ms ?? 0).toFixed(1)} ms`,
          },
        ]}
      />

      <Panel className="p-4">
        <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
          <div className="flex flex-col gap-1.5">
            <span className="text-[12px] font-medium text-secondary">{ta("logsDays")}</span>
            <div className="flex flex-wrap items-center gap-1">
              {[1, 7, 30].map((d) => (
                <Button
                  key={d}
                  size="sm"
                  variant={!dateFrom && !dateTo && days === d ? "primary" : "secondary"}
                  onClick={() => applyDays(d)}
                >
                  {d}d
                </Button>
              ))}
              {dateFrom || dateTo ? (
                <Button size="sm" variant="ghost" onClick={clearDateRange}>
                  {ta("logsDateClear")}
                </Button>
              ) : null}
            </div>
          </div>
          <div className="flex flex-col gap-1.5">
            <label htmlFor="logs-status-filter" className="text-[12px] font-medium text-secondary">
              {ta("logsStatus")}
            </label>
            <select
              id="logs-status-filter"
              value={status}
              onChange={(e) => applyFilter(setStatus, e.target.value)}
              className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
            >
              <option value="all">{ta("logsAll")}</option>
              <option value="ok">{ta("logsOk")}</option>
              <option value="error">{ta("logsError")}</option>
            </select>
          </div>
          <Input
            id="logs-date-from"
            type="date"
            label={ta("logsDateFrom")}
            data-testid="logs-date-from"
            value={dateFrom}
            onChange={(e) => applyFilter(setDateFrom, e.target.value)}
            className="tabular-mono"
          />
          <Input
            id="logs-date-to"
            type="date"
            label={ta("logsDateTo")}
            data-testid="logs-date-to"
            value={dateTo}
            onChange={(e) => applyFilter(setDateTo, e.target.value)}
            className="tabular-mono"
          />
          <Input
            label={ta("logsUserId")}
            value={userId}
            onChange={(e) => applyFilter(setUserId, e.target.value)}
            placeholder={ta("logsUserIdPlaceholder")}
            className="tabular-mono"
          />
          <Input
            label={ta("logsModelId")}
            value={modelId}
            onChange={(e) => applyFilter(setModelId, e.target.value)}
            placeholder={ta("logsModelIdPlaceholder")}
            className="tabular-mono"
          />
          <Input
            label={ta("logsProviderId")}
            value={providerId}
            onChange={(e) => applyFilter(setProviderId, e.target.value)}
            placeholder={ta("logsProviderIdPlaceholder")}
            className="tabular-mono"
          />
          <Input
            label={ta("logsErrorCode")}
            value={errorCode}
            onChange={(e) => applyFilter(setErrorCode, e.target.value)}
            placeholder={ta("logsErrorCodePlaceholder")}
            className="tabular-mono"
          />
        </div>
      </Panel>

      <Panel>
        <PanelHeader
          title={ta("requestLogs")}
          action={
            <span className="text-[12px] text-tertiary tabular-mono">
              {(data?.total ?? 0).toLocaleString()} {ta("logsRecordsHint")}
            </span>
          }
        />
        <div className="p-3">
          {loading && !data ? (
            <SkeletonBar className="h-40 w-full" />
          ) : (
            <DataTable
              columns={columns}
              rows={data?.data ?? []}
              rowKey={(r) => r.request_id}
              selectedKey={selectedId ?? undefined}
              onRowSelect={(row) => setSelectedId(row.request_id)}
              emptyMessage={ta("logsEmpty")}
              className="border-0"
            />
          )}
        </div>
        <Pagination
          page={Math.floor(offset / PAGE_LIMIT) + 1}
          pageSize={PAGE_LIMIT}
          total={data?.total ?? 0}
          onPageChange={(p) => setOffset((p - 1) * PAGE_LIMIT)}
        />
      </Panel>

      <RequestDetailDrawer
        requestId={selectedId}
        currency={currency}
        onClose={() => setSelectedId(null)}
      />
    </div>
  );
}
