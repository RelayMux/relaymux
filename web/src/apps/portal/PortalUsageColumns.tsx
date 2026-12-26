import { ModelVendorIcon, StatusDot, type ColumnDef } from "@/components/ui";
import type { MessageKey } from "@/i18n/en";
import type { PortalUsageKey } from "@/i18n/en-portal-usage";
import type { SurfaceKey } from "@/i18n/en-surface";
import type { ReferenceMoney } from "@/lib/display-currency-context";
import { formatOutputTps, requestOutputTps } from "@/lib/usage-trend";
import { fundingLabel } from "./portal-labels";
import { portalUsageDurationLabel, portalUsageTtftLabel } from "./PortalUsageUtils";
import { formatUsageMoney } from "./portal-format";
import type { PortalUsageRow } from "./types";

function formatCompactDateTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  const mm = String(date.getMonth() + 1).padStart(2, "0");
  const dd = String(date.getDate()).padStart(2, "0");
  const hh = String(date.getHours()).padStart(2, "0");
  const mi = String(date.getMinutes()).padStart(2, "0");
  const ss = String(date.getSeconds()).padStart(2, "0");
  return `${mm}-${dd} ${hh}:${mi}:${ss}`;
}

export function buildPortalUsageColumns({
  t,
  tu,
  tx,
  currency,
  referenceMoney,
}: {
  t: (key: MessageKey) => string;
  tu: (key: PortalUsageKey) => string;
  tx: (key: SurfaceKey) => string;
  currency: string;
  referenceMoney: ReferenceMoney;
}): ColumnDef<PortalUsageRow>[] {
  return [
    {
      key: "time",
      header: t("portal.usageTime"),
      sortable: true,
      sortValue: (r) => (r.created_at ? new Date(r.created_at).getTime() : 0),
      cell: (r) => (
        <span className="whitespace-nowrap tabular-nums text-fg-2" title={r.created_at || undefined}>
          {r.created_at ? formatCompactDateTime(r.created_at) : "--"}
        </span>
      ),
    },
    {
      key: "model",
      header: t("portal.usageModel"),
      cell: (r) => (
        <div className="flex flex-col items-start gap-0.5">
          <div className="flex min-w-0 items-center gap-2">
            <ModelVendorIcon modelId={r.model_id} size="sm" />
            <span className="font-medium text-fg">{r.model_id}</span>
          </div>
          <span className="text-[12px] text-fg-3">
            {fundingLabel(r.funding_source || "wallet", tx)}
          </span>
        </div>
      ),
    },
    {
      key: "protocol",
      header: t("portal.usageProtocol"),
      cell: (r) => <span className="text-[12px] text-fg-2">{r.protocol || "--"}</span>,
    },
    {
      key: "tokens",
      header: t("portal.usageTokens"),
      sortable: true,
      sortValue: (r) => (r.input_tokens ?? 0) + (r.output_tokens ?? 0),
      align: "right",
      cell: (r) => (
        <span className="whitespace-nowrap tabular-nums text-fg">
          {r.input_tokens.toLocaleString()} <span className="text-fg-3">/</span>{" "}
          {r.output_tokens.toLocaleString()}
        </span>
      ),
    },
    {
      key: "cacheRead",
      header: tu("portalUsage.cacheRead"),
      align: "right",
      cell: (r) => (
        <span className="tabular-nums text-fg-2">
          {(r.cached_input_tokens ?? 0).toLocaleString()}
        </span>
      ),
    },
    {
      key: "cacheWrite",
      header: tu("portalUsage.cacheWrite"),
      align: "right",
      cell: (r) => (
        <span className="tabular-nums text-fg-2">
          {(r.cache_write_tokens ?? 0).toLocaleString()}
        </span>
      ),
    },
    {
      key: "timing",
      header: tu("portalUsage.timing"),
      sortable: true,
      sortValue: (r) => r.duration_ms ?? 0,
      align: "right",
      cell: (r) => (
        <span className="inline-flex flex-col items-end gap-0.5 whitespace-nowrap tabular-nums">
          <span className="text-fg">{portalUsageTtftLabel(r)}</span>
          <span className="text-[12px] text-fg-3">{portalUsageDurationLabel(r)}</span>
        </span>
      ),
    },
    {
      key: "outputTps",
      header: tu("portalUsage.outputTps"),
      align: "right",
      cell: (r) => (
        <span className="whitespace-nowrap tabular-nums text-fg-2">
          {formatOutputTps(requestOutputTps(r))}
        </span>
      ),
    },
    {
      key: "charge",
      header: t("portal.usageCharge"),
      sortable: true,
      sortValue: (r) => r.charge_micro,
      align: "right",
      cell: (r) => {
        const { value, original } = formatUsageMoney(r.charge_micro_exact ?? r.charge_micro, r.currency, currency, referenceMoney);
        return <span className="whitespace-nowrap font-medium tabular-mono text-fg" title={original}>{value}</span>;
      },
    },
    {
      key: "status",
      header: t("portal.usageStatusCode"),
      align: "right",
      cell: (r) => {
        const failed = Boolean(r.error_code) || r.status_code >= 400;
        return (
          <StatusDot
            tone={failed ? "danger" : "healthy"}
            label={r.error_code ? `${r.status_code} · ${r.error_code}` : String(r.status_code)}
          />
        );
      },
    },
  ];
}
