import { Download, RefreshCw } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  Button,
  DataTable,
  Input,
  MetricStrip,
  Pagination,
  Panel,
  SkeletonBar,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { PortalUsageDrawer } from "./PortalUsageDrawer";
import { fundingLabel, TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
import type { PortalApiKey, PortalUsageResponse, PortalUsageRow } from "./types";

const CSV_COLUMNS = [
  "request_id",
  "created_at",
  "model_id",
  "protocol",
  "endpoint",
  "is_stream",
  "input_tokens",
  "output_tokens",
  "cached_input_tokens",
  "charge_micro",
  "funding_source",
  "wallet_debit_micro",
  "allowance_micro",
  "debt_micro",
  "ttft_ms",
  "duration_ms",
  "status_code",
  "error_code",
];

export function PortalUsageSection({
  currency,
  keys,
}: {
  currency: string;
  keys: PortalApiKey[];
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const [days, setDays] = useState(30);
  const [dateFrom, setDateFrom] = useState("");
  const [dateTo, setDateTo] = useState("");
  const [model, setModel] = useState("");
  const [apiKeyId, setApiKeyId] = useState("");
  const [status, setStatus] = useState("all");
  const [limit, setLimit] = useState(50);
  const [offset, setOffset] = useState(0);
  const [data, setData] = useState<PortalUsageResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [errorMsg, setErrorMsg] = useState("");
  const [selected, setSelected] = useState<PortalUsageRow | null>(null);
  const requestSeq = useRef(0);
  const hasActiveFilters =
    days !== 30 ||
    dateFrom !== "" ||
    dateTo !== "" ||
    model.trim() !== "" ||
    apiKeyId !== "" ||
    status !== "all";

  const load = useCallback(async () => {
    if (dateFrom && dateTo && dateFrom > dateTo) {
      requestSeq.current += 1;
      setLoading(false);
      setErrorMsg(t("portal.usageInvalidDateRange"));
      return;
    }
    const seq = ++requestSeq.current;
    setLoading(true);
    setErrorMsg("");
    try {
      const params = new URLSearchParams({ limit: String(limit), offset: String(offset) });
      if (dateFrom || dateTo) {
        if (dateFrom) params.set("from", dateFrom);
        if (dateTo) params.set("to", dateTo);
      } else {
        params.set("days", String(days));
      }
      if (model.trim()) params.set("model", model.trim());
      if (apiKeyId) params.set("api_key_id", apiKeyId);
      if (status !== "all") params.set("status", status);
      const res = await apiRequest<PortalUsageResponse>(`/api/v1/portal/usage?${params.toString()}`);
      if (seq !== requestSeq.current) return;
      setData(res);
    } catch (err) {
      if (seq !== requestSeq.current) return;
      setErrorMsg(err instanceof ApiError ? err.message : t("portal.loadingFailed"));
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, [apiKeyId, dateFrom, dateTo, days, limit, model, offset, status, t]);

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

  function clearDates() {
    setDateFrom("");
    setDateTo("");
    setOffset(0);
  }

  function resetFilters() {
    setDays(30);
    setDateFrom("");
    setDateTo("");
    setModel("");
    setApiKeyId("");
    setStatus("all");
    setOffset(0);
    setSelected(null);
  }

  function handlePageSizeChange(size: number) {
    setLimit(size);
    setOffset(0);
    setSelected(null);
  }

  function exportCsv() {
    const rows = data?.data ?? [];
    const escapeCell = (value: unknown) => {
      const text = String(value ?? "");
      return /[",\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text;
    };
    const lines = [
      CSV_COLUMNS.join(","),
      ...rows.map((row) =>
        CSV_COLUMNS.map((col) => escapeCell(row[col as keyof PortalUsageRow])).join(","),
      ),
    ];
    const blobUrl = URL.createObjectURL(new Blob([lines.join("\n")], { type: "text/csv;charset=utf-8" }));
    const anchor = document.createElement("a");
    anchor.href = blobUrl;
    anchor.download =
      dateFrom || dateTo
        ? `portal-usage-${dateFrom || "start"}-to-${dateTo || "today"}.csv`
        : `portal-usage-${days}d.csv`;
    anchor.click();
    URL.revokeObjectURL(blobUrl);
  }

  const summary = data?.summary;
  const columns: ColumnDef<PortalUsageRow>[] = [
    {
      key: "time",
      header: t("portal.usageTime"),
      sortable: true,
      sortValue: (r) => (r.created_at ? new Date(r.created_at).getTime() : 0),
      cell: (r) => (
        <span className="whitespace-nowrap text-secondary">
          {r.created_at ? new Date(r.created_at).toLocaleString() : "--"}
        </span>
      ),
    },
    {
      key: "model",
      header: t("portal.usageModel"),
      sortable: true,
      sortValue: (r) => r.model_id,
      cell: (r) => (
        <div className="flex flex-col items-start gap-0.5">
          <span className="font-medium text-primary tabular-mono">{r.model_id}</span>
          <span className="text-[12px] text-tertiary">
            {fundingLabel(r.funding_source || "wallet", tx)}
          </span>
        </div>
      ),
    },
    {
      key: "protocol",
      header: t("portal.usageProtocol"),
      sortable: true,
      sortValue: (r) => r.protocol || "",
      cell: (r) => <span className="text-[12px] text-secondary tabular-mono">{r.protocol || "--"}</span>,
    },
    {
      key: "tokens",
      header: t("portal.usageTokens"),
      sortable: true,
      sortValue: (r) => (r.input_tokens ?? 0) + (r.output_tokens ?? 0),
      mono: true,
      align: "right",
      cell: (r) => `${r.input_tokens.toLocaleString()} / ${r.output_tokens.toLocaleString()}`,
    },
    {
      key: "cached",
      header: t("portal.usageCached"),
      sortable: true,
      sortValue: (r) => r.cached_input_tokens ?? 0,
      mono: true,
      align: "right",
      cell: (r) => (r.cached_input_tokens ?? 0).toLocaleString(),
    },
    {
      key: "latency",
      header: t("portal.usageLatency"),
      sortable: true,
      sortValue: (r) => r.duration_ms ?? 0,
      mono: true,
      align: "right",
      cell: (r) => `${r.ttft_ms ?? 0}ms / ${r.duration_ms ?? 0}ms`,
    },
    {
      key: "charge",
      header: t("portal.usageCharge"),
      sortable: true,
      sortValue: (r) => r.charge_micro,
      mono: true,
      align: "right",
      cell: (r) => formatMicroAmount(r.charge_micro, currency, 4),
    },
    {
      key: "status",
      header: t("portal.usageStatusCode"),
      sortable: true,
      sortValue: (r) => r.status_code,
      align: "right",
      cell: (r) => {
        const failed = Boolean(r.error_code) || r.status_code >= 400;
        return (
          <span className="inline-flex items-center gap-1.5">
            <StatusDot tone={failed ? "danger" : "healthy"} />
            <span className={`tabular-mono ${failed ? "text-danger" : "text-healthy"}`}>
              {r.status_code}
            </span>
            {r.error_code ? (
              <span className="text-[12px] text-danger">{r.error_code}</span>
            ) : null}
          </span>
        );
      },
    },
  ];

  return (
    <div data-testid="portal-usage-section" className="space-y-6">
      <header className="min-w-0">
        <h1 className="text-[24px] font-semibold tracking-[-0.02em] text-primary">{t("portal.usageLedger")}</h1>
      </header>

      {errorMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-bg px-3.5 py-2.5 text-[14px] text-danger">
          {errorMsg}
        </div>
      ) : null}

      <MetricStrip
        items={[
          { label: t("portal.usageRequests"), value: (summary?.requests ?? 0).toLocaleString() },
          { label: t("portal.usageErrorsMetric"), value: (summary?.errors ?? 0).toLocaleString(), tone: (summary?.errors ?? 0) > 0 ? "warning" : "default" },
          { label: t("portal.usageTokens"), value: `${(summary?.input_tokens ?? 0).toLocaleString()} / ${(summary?.output_tokens ?? 0).toLocaleString()}` },
          { label: t("portal.usageCharge"), value: formatMicroAmount(summary?.charge_micro ?? 0, currency), tone: "accent" },
        ]}
      />

      <Panel className="p-5">
        <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
          <div className="col-span-2 flex flex-col gap-1.5 md:col-span-1">
            <span className="text-[12px] font-medium text-secondary">{t("portal.usageDays")}</span>
            <div className="flex flex-wrap items-center gap-1.5">
              {[7, 30, 90].map((d) => (
                <Button key={d} variant={!dateFrom && !dateTo && days === d ? "primary" : "secondary"} onClick={() => applyDays(d)}>
                  {d}d
                </Button>
              ))}
              {dateFrom || dateTo ? (
                <Button variant="ghost" onClick={clearDates}>
                  {t("portal.usageDateClear")}
                </Button>
              ) : null}
            </div>
          </div>
          <div className="col-span-2 flex min-w-0 flex-col gap-1.5 md:col-span-1">
            <label htmlFor="portal-usage-status" className="text-[12px] font-medium text-secondary">{t("portal.usageStatus")}</label>
            <select
              id="portal-usage-status"
              value={status}
              onChange={(e) => applyFilter(setStatus, e.target.value)}
              className="h-9 w-full min-w-0 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
            >
              <option value="all">{t("portal.usageAll")}</option>
              <option value="ok">{t("portal.usageOk")}</option>
              <option value="error">{t("portal.usageErrors")}</option>
            </select>
          </div>
          <div className="col-span-2 flex min-w-0 flex-col gap-1.5 md:col-span-1">
            <label htmlFor="portal-usage-key" className="text-[12px] font-medium text-secondary">{t("portal.usageApiKey")}</label>
            <select
              id="portal-usage-key"
              value={apiKeyId}
              onChange={(e) => applyFilter(setApiKeyId, e.target.value)}
              className="h-9 w-full min-w-0 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
            >
              <option value="">{t("common.all")}</option>
              {keys.map((key) => (
                <option key={key.id} value={key.id}>{key.name} ({key.key_prefix})</option>
              ))}
            </select>
          </div>
          <Input id="portal-usage-model" label={t("portal.usageModel")} value={model} onChange={(e) => applyFilter(setModel, e.target.value)} placeholder={t("portal.usageModelPlaceholder")} className="tabular-mono" containerClassName="col-span-2 min-w-0 md:col-span-1" />
          <Input id="portal-usage-date-from" type="date" label={t("portal.usageDateFrom")} data-testid="portal-usage-date-from" value={dateFrom} onChange={(e) => applyFilter(setDateFrom, e.target.value)} className="tabular-mono" containerClassName="col-span-2 min-w-0 md:col-span-1" />
          <Input id="portal-usage-date-to" type="date" label={t("portal.usageDateTo")} data-testid="portal-usage-date-to" value={dateTo} onChange={(e) => applyFilter(setDateTo, e.target.value)} className="tabular-mono" containerClassName="col-span-2 min-w-0 md:col-span-1" />
          <div className="col-span-2 flex flex-wrap items-end gap-2 md:col-span-2">
            <Button variant="secondary" onClick={() => void load()}>
              <RefreshCw className="h-3.5 w-3.5" />
              <span>{t("portal.refresh")}</span>
            </Button>
            <Button variant="secondary" onClick={exportCsv} data-testid="portal-usage-export">
              <Download className="h-3.5 w-3.5" />
              <span>{t("portal.usageExportCsv")}</span>
            </Button>
          </div>
        </div>
      </Panel>

      <Panel className="p-5">
        {loading && !data ? (
          <SkeletonBar className="h-40 w-full" />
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
              <span className="flex flex-wrap items-center gap-3 text-[12px] text-tertiary">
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
