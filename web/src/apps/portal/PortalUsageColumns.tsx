import { StatusDot, type ColumnDef } from "@/components/ui";
import type { MessageKey } from "@/i18n/en";
import type { PortalUsageKey } from "@/i18n/en-portal-usage";
import type { SurfaceKey } from "@/i18n/en-surface";
import { formatMicroAmount } from "@/lib/api";
import {
  formatOutputTps,
  requestOutputTps,
} from "@/lib/usage-trend";
import { fundingLabel } from "./portal-labels";
import { portalUsageDurationLabel, portalUsageTtftLabel } from "./PortalUsageUtils";
import type { PortalUsageRow } from "./types";

export function buildPortalUsageColumns({
  t,
  tu,
  tx,
  currency,
}: {
  t: (key: MessageKey) => string;
  tu: (key: PortalUsageKey) => string;
  tx: (key: SurfaceKey) => string;
  currency: string;
}): ColumnDef<PortalUsageRow>[] {
  return [
    {
      key: "time",
      header: t("portal.usageTime"),
      sortable: true,
      sortValue: (r) => (r.created_at ? new Date(r.created_at).getTime() : 0),
      cell: (r) => (
        <span className="whitespace-nowrap text-arco-text-2">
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
          <span className="font-medium text-arco-text-1 tabular-mono">{r.model_id}</span>
          <span className="text-[12px] text-arco-text-3">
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
      cell: (r) => <span className="text-[12px] text-arco-text-2 tabular-mono">{r.protocol || "--"}</span>,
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
      key: "cacheRead",
      header: tu("portalUsage.cacheRead"),
      sortable: true,
      sortValue: (r) => r.cached_input_tokens ?? 0,
      mono: true,
      align: "right",
      cell: (r) => (r.cached_input_tokens ?? 0).toLocaleString(),
    },
    {
      key: "cacheWrite",
      header: tu("portalUsage.cacheWrite"),
      sortable: true,
      sortValue: (r) => r.cache_write_tokens ?? 0,
      mono: true,
      align: "right",
      cell: (r) => (r.cache_write_tokens ?? 0).toLocaleString(),
    },
    {
      key: "timing",
      header: tu("portalUsage.timing"),
      sortable: true,
      sortValue: (r) => r.duration_ms ?? 0,
      align: "right",
      cell: (r) => (
        <span className="inline-flex flex-col items-end gap-0.5 whitespace-nowrap tabular-mono">
          <span>{portalUsageTtftLabel(r)}</span>
          <span className="text-[12px] text-arco-text-3">{portalUsageDurationLabel(r)}</span>
        </span>
      ),
    },
    {
      key: "outputTps",
      header: tu("portalUsage.outputTps"),
      sortable: true,
      sortValue: (r) => requestOutputTps(r) ?? -1,
      mono: true,
      align: "right",
      cell: (r) => (
        <span className="whitespace-nowrap">{formatOutputTps(requestOutputTps(r))}</span>
      ),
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
            <span className={`tabular-mono ${failed ? "text-arco-danger-6" : "text-arco-success-6"}`}>
              {r.status_code}
            </span>
            {r.error_code ? (
              <span className="text-[12px] text-arco-danger-6">{r.error_code}</span>
            ) : null}
          </span>
        );
      },
    },
  ];
}
