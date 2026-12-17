import { Download, RefreshCw } from "lucide-react";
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
import { useI18n } from "@/i18n";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { PortalUsageDrawer } from "./PortalUsageDrawer";
import type { PortalApiKey, PortalUsageResponse, PortalUsageRow } from "./types";

const PAGE_LIMIT = 50;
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
  const [days, setDays] = useState(30);
  const [dateFrom, setDateFrom] = useState("");
  const [dateTo, setDateTo] = useState("");
  const [model, setModel] = useState("");
  const [apiKeyId, setApiKeyId] = useState("");
  const [status, setStatus] = useState("all");
  const [offset, setOffset] = useState(0);
  const [data, setData] = useState<PortalUsageResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [errorMsg, setErrorMsg] = useState("");
  const [selected, setSelected] = useState<PortalUsageRow | null>(null);

  const load = useCallback(async () => {
    if (dateFrom && dateTo && dateFrom > dateTo) {
      setLoading(false);
      setErrorMsg(t("portal.usageInvalidDateRange"));
      return;
    }
    setLoading(true);
    setErrorMsg("");
    try {
      const params = new URLSearchParams({ limit: String(PAGE_LIMIT), offset: String(offset) });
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
      setData(res);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : t("portal.loadingFailed"));
    } finally {
      setLoading(false);
    }
  }, [apiKeyId, dateFrom, dateTo, days, model, offset, status, t]);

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
      mono: true,
      cell: (r) => (
        <span className="whitespace-nowrap text-[12px] text-secondary">
          {r.created_at ? new Date(r.created_at).toLocaleString() : "--"}
        </span>
      ),
    },
    {
      key: "model",
      header: t("portal.usageModel"),
      mono: true,
      cell: (r) => (
        <div className="flex flex-col items-start gap-0.5">
          <span className="font-medium text-primary">{r.model_id}</span>
          <Badge>{r.funding_source || "wallet"}</Badge>
        </div>
      ),
    },
    { key: "protocol", header: t("portal.usageProtocol"), mono: true, cell: (r) => <span className="text-secondary">{r.protocol || "--"}</span> },
    { key: "tokens", header: t("portal.usageTokens"), mono: true, align: "right", cell: (r) => `${r.input_tokens.toLocaleString()} / ${r.output_tokens.toLocaleString()}` },
    { key: "cached", header: t("portal.usageCached"), mono: true, align: "right", cell: (r) => (r.cached_input_tokens ?? 0).toLocaleString() },
    { key: "latency", header: t("portal.usageLatency"), mono: true, align: "right", cell: (r) => `${r.ttft_ms ?? 0}ms / ${r.duration_ms ?? 0}ms` },
    { key: "charge", header: t("portal.usageCharge"), mono: true, align: "right", cell: (r) => formatMicroAmount(r.charge_micro, currency, 4) },
    {
      key: "status",
      header: t("portal.usageStatusCode"),
      align: "right",
      cell: (r) => (
        <Badge tone={r.error_code || r.status_code >= 400 ? "danger" : "healthy"}>
          {r.status_code}
          {r.error_code ? ` · ${r.error_code}` : ""}
        </Badge>
      ),
    },
  ];

  return (
    <div data-testid="portal-usage-section" className="space-y-4">
      {errorMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-bg px-3 py-2 text-[12px] text-danger">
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

      <Panel className="p-4">
        <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
          <div className="flex flex-col gap-1.5">
            <span className="text-[12px] font-medium text-secondary">{t("portal.usageDays")}</span>
            <div className="flex flex-wrap items-center gap-1">
              {[7, 30, 90].map((d) => (
                <Button key={d} size="sm" variant={!dateFrom && !dateTo && days === d ? "primary" : "secondary"} onClick={() => applyDays(d)}>
                  {d}d
                </Button>
              ))}
              {dateFrom || dateTo ? (
                <Button size="sm" variant="ghost" onClick={clearDates}>
                  {t("portal.usageDateClear")}
                </Button>
              ) : null}
            </div>
          </div>
          <div className="flex flex-col gap-1.5">
            <label htmlFor="portal-usage-status" className="text-[12px] font-medium text-secondary">{t("portal.usageStatus")}</label>
            <select id="portal-usage-status" value={status} onChange={(e) => applyFilter(setStatus, e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
              <option value="all">{t("portal.usageAll")}</option>
              <option value="ok">{t("portal.usageOk")}</option>
              <option value="error">{t("portal.usageErrors")}</option>
            </select>
          </div>
          <div className="flex flex-col gap-1.5">
            <label htmlFor="portal-usage-key" className="text-[12px] font-medium text-secondary">{t("portal.usageApiKey")}</label>
            <select id="portal-usage-key" value={apiKeyId} onChange={(e) => applyFilter(setApiKeyId, e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
              <option value="">{t("common.all")}</option>
              {keys.map((key) => (
                <option key={key.id} value={key.id}>{key.name} ({key.key_prefix})</option>
              ))}
            </select>
          </div>
          <Input id="portal-usage-model" label={t("portal.usageModel")} value={model} onChange={(e) => applyFilter(setModel, e.target.value)} placeholder={t("portal.usageModelPlaceholder")} className="tabular-mono" />
          <Input id="portal-usage-date-from" type="date" label={t("portal.usageDateFrom")} data-testid="portal-usage-date-from" value={dateFrom} onChange={(e) => applyFilter(setDateFrom, e.target.value)} className="tabular-mono" />
          <Input id="portal-usage-date-to" type="date" label={t("portal.usageDateTo")} data-testid="portal-usage-date-to" value={dateTo} onChange={(e) => applyFilter(setDateTo, e.target.value)} className="tabular-mono" />
          <div className="col-span-2 flex flex-wrap items-end gap-1.5 md:col-span-2">
            <Button size="sm" variant="secondary" onClick={() => void load()}>
              <RefreshCw className="h-3.5 w-3.5" />
              <span>{t("portal.refresh")}</span>
            </Button>
            <Button size="sm" variant="secondary" onClick={exportCsv} data-testid="portal-usage-export">
              <Download className="h-3.5 w-3.5" />
              <span>{t("portal.usageExportCsv")}</span>
            </Button>
          </div>
        </div>
      </Panel>

      <Panel>
        <PanelHeader
          title={t("portal.usageLedger")}
          action={<span className="text-[12px] text-tertiary tabular-mono">{(data?.total ?? 0).toLocaleString()} {t("portal.records")}</span>}
        />
        <div className="p-3">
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

      <PortalUsageDrawer row={selected} currency={currency} onClose={() => setSelected(null)} />
    </div>
  );
}
