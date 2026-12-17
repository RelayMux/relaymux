import { RefreshCw } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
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
import { AdminPageHeader } from "./AdminPageHeader";
import { useStableAdminText } from "./adminStableText";
import { RequestDetailDrawer } from "./RequestDetailDrawer";
import type { LogsDrilldown } from "./telemetry";
import type { AdminUsageItem, AdminUsageResponse } from "./types";

export function RequestLogsView({ preset }: { preset?: LogsDrilldown | null } = {}) {
  const ta = useStableAdminText();
  const requestSeq = useRef(0);
  const [days, setDays] = useState(preset?.days ?? 7);
  const [dateFrom, setDateFrom] = useState(preset?.from ?? "");
  const [dateTo, setDateTo] = useState(preset?.to ?? "");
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
    if (dateFrom && dateTo && dateFrom > dateTo) {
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
      if (reqId !== requestSeq.current) return;
      setData(res);
    } catch (err) {
      if (reqId !== requestSeq.current) return;
      setErrMsg(err instanceof ApiError ? err.message : ta("logsLoadFailed"));
    } finally {
      if (reqId === requestSeq.current) setLoading(false);
    }
  }, [days, dateFrom, dateTo, userId, modelId, providerId, status, errorCode, offset, limit, ta]);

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

  function resetFilters() {
    setDays(7);
    setDateFrom("");
    setDateTo("");
    setUserId("");
    setModelId("");
    setProviderId("");
    setStatus("all");
    setErrorCode("");
    setOffset(0);
  }

  const summary = data?.summary;
  const hasActiveFilters =
    days !== 7 ||
    dateFrom !== "" ||
    dateTo !== "" ||
    status !== "all" ||
    userId.trim() !== "" ||
    modelId.trim() !== "" ||
    providerId.trim() !== "" ||
    errorCode.trim() !== "";

  const columns: ColumnDef<AdminUsageItem>[] = [
    {
      key: "time",
      header: ta("logsColTime"),
      sortable: true,
      sortValue: (r) => new Date(r.created_at).getTime(),
      cell: (r) => new Date(r.created_at).toLocaleString(),
    },
    {
      key: "request",
      header: ta("logsColRequestId"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.request_id,
      cell: (r) => <span className="font-medium text-primary">{r.request_id.slice(0, 14)}</span>,
    },
    {
      key: "model",
      header: ta("logsColModel"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.model_id,
      cell: (r) => r.model_id,
    },
    {
      key: "user",
      header: ta("logsColUser"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.user_id,
      cell: (r) => <span className="text-secondary">{r.user_id.slice(0, 10)}</span>,
    },
    {
      key: "provider",
      header: ta("logsColProvider"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.provider_id || "",
      cell: (r) => <span className="text-secondary">{r.provider_id || "--"}</span>,
    },
    {
      key: "status",
      header: ta("logsColStatus"),
      align: "right",
      sortable: true,
      sortValue: (r) => r.status_code,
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
      sortable: true,
      sortValue: (r) => r.input_tokens + r.output_tokens,
      cell: (r) => `${r.input_tokens.toLocaleString()} / ${r.output_tokens.toLocaleString()}`,
    },
    {
      key: "charge",
      header: `${ta("logsColCharge")} (${currency || ta("logsBase")})`,
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.charge_micro,
      cell: (r) => formatMicroAmount(r.charge_micro, currency),
    },
    {
      key: "duration",
      header: ta("logsColDuration"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.duration_ms,
      cell: (r) => `${r.duration_ms}ms`,
    },
  ];

  return (
    <div data-testid="admin-request-logs" className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader
        section="logs"
        actions={
          <Button variant="secondary" onClick={() => void load()}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{ta("refresh")}</span>
          </Button>
        }
      />

      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">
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

      <Panel className="p-5">
        <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
          <div className="flex flex-col gap-1.5">
            <span className="text-[12px] font-medium text-secondary">{ta("logsDays")}</span>
            <div className="flex flex-wrap items-center gap-1">
              {[1, 7, 30, 90].map((d) => (
                <Button
                  key={d}
                  size="sm"
                  variant={!dateFrom && !dateTo && days === d ? "primary" : "secondary"}
                  onClick={() => applyDays(d)}
                >
                  {ta("dayShort").replace("{d}", String(d))}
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
              className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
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
          />
          <Input
            id="logs-date-to"
            type="date"
            label={ta("logsDateTo")}
            data-testid="logs-date-to"
            value={dateTo}
            onChange={(e) => applyFilter(setDateTo, e.target.value)}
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
          title={ta("logsTableTitle")}
          action={
            <span className="text-[12px] text-tertiary">
              <span className="tabular-mono">{(data?.total ?? 0).toLocaleString()}</span> {ta("logsRecordsHint")}
            </span>
          }
        />
        {loading && !data ? (
          <div className="p-5">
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
            toolbarRight={<span className="text-[12px] text-tertiary">{ta("tableSortScopeHint")}</span>}
            framed={false}
          />
        )}
        <Pagination
          page={Math.floor(offset / limit) + 1}
          pageSize={limit}
          total={data?.total ?? 0}
          onPageChange={(p) => setOffset((p - 1) * limit)}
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
