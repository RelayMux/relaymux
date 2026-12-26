import { Badge, Drawer, ModelVendorIcon } from "@/components/ui";
import type { ReactNode } from "react";
import {
  formatOutputTps,
  requestOutputTps,
} from "@/lib/usage-trend";
import { useI18n } from "@/i18n";
import { usePortalUsageText } from "@/i18n/portal-usage";
import { useSurfaceText } from "@/i18n/surface";
import { useReferenceMoney } from "@/lib/display-currency-context";
import { fundingLabel } from "./portal-labels";
import { formatUsageMoney } from "./portal-format";
import { portalUsageDurationLabel, portalUsageTtftLabel } from "./PortalUsageUtils";
import type { PortalUsageRow } from "./types";

function MetaRow({ label, value, mono = false }: { label: string; value: ReactNode; mono?: boolean }) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-border py-2 text-[14px] last:border-b-0">
      <span className="shrink-0 text-fg-2">{label}</span>
      <span
        className={
          mono
            ? "min-w-0 truncate text-right text-fg tabular-mono"
            : "min-w-0 break-words text-right text-fg"
        }
      >
        {value || "--"}
      </span>
    </div>
  );
}

export function PortalUsageDrawer({
  row,
  currency,
  onClose,
}: {
  row: PortalUsageRow | null;
  currency: string;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const tu = usePortalUsageText();
  const tx = useSurfaceText();
  const referenceMoney = useReferenceMoney();
  function amount(micro: string | number) {
    const { value, original } = formatUsageMoney(micro, row?.currency, currency, referenceMoney);
    return (
      <span className="tabular-mono">
        <span>{value}</span>
        {original && <span className="block text-[12px] text-fg-3">{original}</span>}
      </span>
    );
  }

  return (
    <Drawer
      open={Boolean(row)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t("portal.usageDetailTitle")}
      subtitle={t("portal.usageDetailSubtitle")}
    >
      {row ? (
        <div className="space-y-5">
          <div>
            <MetaRow label={t("portal.usageRequestId")} value={row.request_id} mono />
            <MetaRow label={t("portal.usageTime")} value={new Date(row.created_at).toLocaleString()} />
            <MetaRow
              label={t("portal.usageModel")}
              value={
                <span className="inline-flex max-w-full items-center justify-end gap-1.5">
                  <ModelVendorIcon modelId={row.model_id} size="sm" />
                  <span className="min-w-0 truncate">{row.model_id}</span>
                </span>
              }
              mono
            />
            <MetaRow label={t("portal.usageProtocol")} value={row.protocol || "--"} mono />
            <MetaRow label={t("portal.usageEndpoint")} value={row.endpoint || "--"} mono />
            <MetaRow label={t("portal.usageStream")} value={row.is_stream ? "SSE" : "JSON"} mono />
            <MetaRow label={t("portal.usageStatusCode")} value={String(row.status_code)} mono />
            <MetaRow label={t("portal.usageError")} value={row.error_code || "--"} mono />
          </div>
          <div>
            <MetaRow label={t("portal.usageTokens")} value={`${row.input_tokens.toLocaleString()} / ${row.output_tokens.toLocaleString()}`} mono />
            <MetaRow label={tu("portalUsage.cacheRead")} value={(row.cached_input_tokens ?? 0).toLocaleString()} mono />
            <MetaRow label={tu("portalUsage.cacheWrite")} value={(row.cache_write_tokens ?? 0).toLocaleString()} mono />
            <MetaRow label={t("portal.usageReasoning")} value={(row.reasoning_tokens ?? 0).toLocaleString()} mono />
          </div>
          <div>
            <MetaRow label={tu("portalUsage.ttft")} value={portalUsageTtftLabel(row)} mono />
            <MetaRow label={tu("portalUsage.duration")} value={portalUsageDurationLabel(row)} mono />
            <MetaRow
              label={tu("portalUsage.generationSpeed")}
              value={formatOutputTps(requestOutputTps(row))}
              mono
            />
          </div>
          <div>
            <div className="flex items-baseline justify-between gap-3 border-b border-border py-2 text-[14px]">
              <span className="shrink-0 text-fg-2">{t("portal.usageFunding")}</span>
              <Badge className="text-[12px]">{fundingLabel(row.funding_source || "wallet", tx)}</Badge>
            </div>
            <MetaRow label={t("portal.usageCharge")} value={amount(row.charge_micro_exact ?? row.charge_micro)} />
            <MetaRow label={t("portal.usageWalletDebit")} value={amount(row.wallet_debit_micro ?? 0)} />
            <MetaRow label={t("portal.usageAllowance")} value={amount(row.allowance_micro ?? 0)} />
            <MetaRow label={t("portal.usageDebt")} value={amount(row.debt_micro ?? 0)} />
          </div>
        </div>
      ) : null}
    </Drawer>
  );
}
