import { Badge, type ColumnDef } from "@/components/ui";
import { formatMicroAmount } from "@/lib/api";
import type { AdminMessageKey } from "./i18n";
import { formatCount } from "./telemetry";
import {
  formatLogDuration,
  formatLogOutputTps,
  requestGenerationTps,
} from "./requestLogFormat";
import type { AdminUsageItem } from "./types";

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
          <span className="font-mono tabular-nums text-arco-text-2" title={iso}>
            {new Date(r.created_at).toLocaleString()}
          </span>
        );
      },
    },
    {
      key: "request",
      header: ta("logsColRequestId"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.request_id,
      cell: (r) => (
        <span className="font-medium text-arco-text-1" title={r.request_id}>
          {r.request_id.slice(0, 14)}
        </span>
      ),
    },
    {
      key: "model",
      header: ta("logsColModel"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.model_id,
      cell: (r) => (
        <span className="block max-w-[220px] truncate" title={r.model_id}>
          {r.model_id}
        </span>
      ),
    },
    {
      key: "user",
      header: ta("logsColUser"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.user_id,
      cell: (r) => (
        <span className="text-arco-text-2" title={r.user_id}>
          {r.user_id.slice(0, 10)}
        </span>
      ),
    },
    {
      key: "provider",
      header: ta("logsColProvider"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.provider_id || "",
      cell: (r) => (
        <span
          className="block max-w-[180px] truncate text-arco-text-2"
          title={r.provider_id || undefined}
        >
          {r.provider_id || "--"}
        </span>
      ),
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
      cell: (r) => (
        <span className="whitespace-nowrap">
          {formatCount(r.input_tokens)} / {formatCount(r.output_tokens)}
        </span>
      ),
    },
    {
      key: "cacheRead",
      header: ta("logsColCacheRead"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.cached_input_tokens ?? 0,
      cell: (r) => formatCount(r.cached_input_tokens),
    },
    {
      key: "cacheWrite",
      header: ta("logsColCacheWrite"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.cache_write_tokens ?? 0,
      cell: (r) => formatCount(r.cache_write_tokens),
    },
    {
      key: "ttft",
      header: ta("logsColTtft"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => (r.ttft_ms > 0 ? r.ttft_ms : -1),
      cell: (r) => (
        <span title={r.ttft_ms > 0 ? `${r.ttft_ms} ms` : undefined}>
          {formatLogDuration(r.ttft_ms)}
        </span>
      ),
    },
    {
      key: "duration",
      header: ta("logsColDuration"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => (r.duration_ms > 0 ? r.duration_ms : -1),
      cell: (r) => (
        <span title={r.duration_ms > 0 ? `${r.duration_ms} ms` : undefined}>
          {formatLogDuration(r.duration_ms)}
        </span>
      ),
    },
    {
      key: "outputTps",
      header: ta("logsColOutputSpeed"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => requestGenerationTps(r) ?? -1,
      cell: (r) => formatLogOutputTps(r),
    },
    {
      key: "charge",
      header: `${ta("logsColCharge")} (${currency || ta("logsBase")})`,
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.charge_micro,
      cell: (r) => (
        <span className="whitespace-nowrap font-medium text-arco-text-1">
          {formatMicroAmount(r.charge_micro, currency)}
        </span>
      ),
    },
  ];
}
