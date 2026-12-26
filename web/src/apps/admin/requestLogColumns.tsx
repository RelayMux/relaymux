import { Badge, ModelVendorIcon, StatusDot, type ColumnDef } from "@/components/ui";
import { formatMicroAmount } from "@/lib/api";
import type { AdminMessageKey } from "./i18n";
import { formatCount } from "./telemetry";
import {
  formatLogDuration,
  formatLogOutputTps,
  sourceLabels,
} from "./requestLogFormat";
import type { AdminUsageItem } from "./types";

function formatCompactTimestamp(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  const mm = String(date.getMonth() + 1).padStart(2, "0");
  const dd = String(date.getDate()).padStart(2, "0");
  const hh = String(date.getHours()).padStart(2, "0");
  const mi = String(date.getMinutes()).padStart(2, "0");
  const ss = String(date.getSeconds()).padStart(2, "0");
  return `${mm}-${dd} ${hh}:${mi}:${ss}`;
}

export function buildRequestLogColumns({
  ta,
  currency,
}: {
  ta: (key: AdminMessageKey) => string;
  currency: string;
}): ColumnDef<AdminUsageItem>[] {
  return [
    {
      key: "time",
      header: ta("logsColTime"),
      sortable: true,
      sortValue: (r) => new Date(r.created_at).getTime(),
      className: "whitespace-nowrap",
      cell: (r) => {
        const iso = new Date(r.created_at).toISOString();
        return (
          <span className="tabular-nums text-fg-2" title={iso}>
            {formatCompactTimestamp(r.created_at)}
          </span>
        );
      },
    },
    {
      key: "model",
      header: ta("logsColModel"),
      cell: (r) => (
        <div className="min-w-0">
          <div className="flex max-w-[200px] min-w-0 items-center gap-2">
            <ModelVendorIcon modelId={r.model_id} size="sm" />
            <span className="truncate font-medium text-fg" title={r.model_id}>
              {r.model_id}
            </span>
          </div>
          <div className="max-w-[200px] truncate text-[12px] text-fg-2 tabular-nums" title={r.request_id}>
            {r.request_id.slice(0, 16)}
          </div>
        </div>
      ),
    },
    {
      key: "request",
      header: ta("logsColRequestId"),
      defaultHidden: true,
      cell: (r) => (
        <span className="font-mono text-[12px] text-fg-2" title={r.request_id}>
          {r.request_id}
        </span>
      ),
    },
    {
      key: "status",
      header: ta("logsColStatus"),
      className: "whitespace-nowrap",
      cell: (r) => {
        const ok = r.status_code >= 200 && r.status_code < 400 && !r.error_code;
        return (
          <StatusDot
            tone={ok ? "healthy" : "danger"}
            label={r.error_code ? `${r.status_code} · ${r.error_code}` : String(r.status_code)}
          />
        );
      },
    },
    {
      key: "session_source",
      header: ta("logsSessionSource"),
      className: "whitespace-nowrap",
      cell: (r) => (
        <Badge tone={r.session_source ? "accent" : "neutral"}>
          {ta(sourceLabels[r.session_source ?? ""])}
        </Badge>
      ),
    },
    {
      key: "user",
      header: ta("logsColUser"),
      cell: (r) => (
        <div className="min-w-0">
          <div className="max-w-[140px] truncate text-fg-2" title={r.user_id}>
            {r.user_id.slice(0, 12)}
          </div>
          {r.provider_id ? (
            <div className="max-w-[140px] truncate text-[12px] text-fg-2" title={r.provider_id}>
              {r.provider_id}
            </div>
          ) : null}
        </div>
      ),
    },
    {
      key: "provider",
      header: ta("logsColProvider"),
      defaultHidden: true,
      cell: (r) => (
        <span className="block max-w-[160px] truncate text-fg-2" title={r.provider_id || undefined}>
          {r.provider_id || "--"}
        </span>
      ),
    },
    {
      key: "tokens",
      header: ta("logsColTokens"),
      align: "right",
      sortable: true,
      sortValue: (r) => r.input_tokens + r.output_tokens,
      cell: (r) => (
        <span className="whitespace-nowrap tabular-nums text-fg">
          {formatCount(r.input_tokens)}{" "}
          <span className="text-fg-2">/</span>{" "}
          {formatCount(r.output_tokens)}
        </span>
      ),
    },
    {
      key: "cacheRead",
      header: ta("logsColCacheRead"),
      align: "right",
      cell: (r) => (
        <span className="tabular-nums text-fg-2">{formatCount(r.cached_input_tokens)}</span>
      ),
    },
    {
      key: "cacheWrite",
      header: ta("logsColCacheWrite"),
      align: "right",
      cell: (r) => (
        <span className="tabular-nums text-fg-2">{formatCount(r.cache_write_tokens)}</span>
      ),
    },
    {
      key: "ttft",
      header: ta("logsColTtft"),
      align: "right",
      cell: (r) => (
        <span className="tabular-nums text-fg-2" title={r.ttft_ms > 0 ? `${r.ttft_ms} ms` : undefined}>
          {formatLogDuration(r.ttft_ms)}
        </span>
      ),
    },
    {
      key: "duration",
      header: ta("logsColDuration"),
      align: "right",
      sortable: true,
      sortValue: (r) => (r.duration_ms > 0 ? r.duration_ms : -1),
      cell: (r) => (
        <span className="tabular-nums text-fg" title={r.duration_ms > 0 ? `${r.duration_ms} ms` : undefined}>
          {formatLogDuration(r.duration_ms)}
        </span>
      ),
    },
    {
      key: "outputTps",
      header: ta("logsColOutputSpeed"),
      align: "right",
      cell: (r) => <span className="tabular-nums text-fg-2">{formatLogOutputTps(r)}</span>,
    },
    {
      key: "charge",
      header: `${ta("logsColCharge")} (${currency || ta("logsBase")})`,
      align: "right",
      sortable: true,
      sortValue: (r) => r.charge_micro,
      cell: (r) => (
        <span className="whitespace-nowrap font-medium tabular-nums text-fg">
          {formatMicroAmount(r.charge_micro_exact ?? r.charge_micro, r.currency || currency)}
        </span>
      ),
    },
  ];
}
