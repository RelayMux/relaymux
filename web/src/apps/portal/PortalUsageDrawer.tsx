import { Badge, Drawer } from "@/components/ui";
import { useI18n } from "@/i18n";
import { formatMicroAmount } from "@/lib/api";
import type { PortalUsageRow } from "./types";

function MetaRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-hairline py-1.5 text-[12px] last:border-b-0">
      <span className="shrink-0 text-secondary">{label}</span>
      <span className="min-w-0 truncate text-right text-primary tabular-mono">{value || "--"}</span>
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
        <div className="space-y-3">
          <div>
            <MetaRow label={t("portal.usageRequestId")} value={row.request_id} />
            <MetaRow label={t("portal.usageTime")} value={new Date(row.created_at).toLocaleString()} />
            <MetaRow label={t("portal.usageModel")} value={row.model_id} />
            <MetaRow label={t("portal.usageProtocol")} value={row.protocol || "--"} />
            <MetaRow label={t("portal.usageEndpoint")} value={row.endpoint || "--"} />
            <MetaRow label={t("portal.usageStream")} value={row.is_stream ? "SSE" : "JSON"} />
            <MetaRow label={t("portal.usageStatusCode")} value={String(row.status_code)} />
            <MetaRow label={t("portal.usageError")} value={row.error_code || "--"} />
          </div>
          <div>
            <MetaRow label={t("portal.usageTokens")} value={`${row.input_tokens.toLocaleString()} / ${row.output_tokens.toLocaleString()}`} />
            <MetaRow label={t("portal.usageCached")} value={(row.cached_input_tokens ?? 0).toLocaleString()} />
            <MetaRow label={t("portal.usageCacheWrite")} value={(row.cache_write_tokens ?? 0).toLocaleString()} />
            <MetaRow label={t("portal.usageReasoning")} value={(row.reasoning_tokens ?? 0).toLocaleString()} />
            <MetaRow label={t("portal.usageLatency")} value={`${row.ttft_ms ?? 0}ms / ${row.duration_ms ?? 0}ms`} />
          </div>
          <div>
            <div className="flex items-baseline justify-between gap-3 border-b border-hairline py-1.5 text-[12px]">
              <span className="shrink-0 text-secondary">{t("portal.usageFunding")}</span>
              <Badge tone="neutral">{row.funding_source || "wallet"}</Badge>
            </div>
            <MetaRow label={t("portal.usageCharge")} value={formatMicroAmount(row.charge_micro, currency, 4)} />
            <MetaRow label={t("portal.usageWalletDebit")} value={formatMicroAmount(row.wallet_debit_micro ?? 0, currency, 4)} />
            <MetaRow label={t("portal.usageAllowance")} value={formatMicroAmount(row.allowance_micro ?? 0, currency, 4)} />
            <MetaRow label={t("portal.usageDebt")} value={formatMicroAmount(row.debt_micro ?? 0, currency, 4)} />
          </div>
        </div>
      ) : null}
    </Drawer>
  );
}
