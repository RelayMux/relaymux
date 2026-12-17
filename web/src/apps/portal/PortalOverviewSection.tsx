import { ArrowRight, Plus, ShieldCheck } from "lucide-react";
import { Badge, Button, DataTable, Panel, PanelHeader, StatusDot, type ColumnDef } from "@/components/ui";
import { useI18n } from "@/i18n";
import { formatMicroAmount } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { PortalQuickConnectPanel } from "./PortalQuickConnectPanel";
import { PortalWindowBar } from "./PortalWindowBar";
import type {
  PortalActiveSub,
  PortalApiKey,
  PortalOverview,
  PortalPublicModel,
} from "./types";

export function PortalOverviewSection({
  brand,
  overview,
  currency,
  activeSub,
  activeKeys,
  models,
  optInBusy,
  onToggleWalletOptIn,
  onNavigateSection,
}: {
  brand: BrandConfig;
  overview: PortalOverview | null;
  currency: string;
  activeSub: PortalActiveSub | null;
  activeKeys: PortalApiKey[];
  models: PortalPublicModel[];
  optInBusy: boolean;
  onToggleWalletOptIn: () => void;
  onNavigateSection: (section: "keys" | "usage" | "billing") => void;
}) {
  const { t } = useI18n();
  const sampleModel = models[0]?.id ?? "gpt-5.2";
  const dailyBars = overview?.daily_usage ?? [];
  const maxDayMicro = Math.max(1, ...dailyBars.map((d) => d.llm_micro + d.multimodal_micro));

  const keyPreviewColumns: ColumnDef<PortalApiKey>[] = [
    { key: "name", header: "Name", mono: true, cell: (r) => <span className="font-medium text-primary">{r.name}</span> },
    { key: "prefix", header: "Key Prefix", mono: true, cell: (r) => <span className="text-secondary">{r.key_prefix}...</span> },
    {
      key: "budget",
      header: "Spend / Cap",
      mono: true,
      align: "right",
      cell: (r) =>
        r.budget_micro !== null
          ? `${formatMicroAmount(r.spent_micro, currency)} / ${formatMicroAmount(r.budget_micro, currency)}`
          : formatMicroAmount(r.spent_micro, currency),
    },
    {
      key: "status",
      header: "Status",
      align: "right",
      cell: (r) => (
        <Badge tone="healthy">
          <StatusDot tone="healthy" label={r.status} />
        </Badge>
      ),
    },
  ];

  return (
    <>
      <Panel className="grid grid-cols-1 divide-y divide-hairline overflow-hidden lg:grid-cols-[minmax(0,1.55fr)_minmax(0,1fr)] lg:divide-x lg:divide-y-0">
        <div className="flex flex-col justify-between gap-4 p-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2.5">
              <span className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                {t("portal.activePlan")}
              </span>
              <Badge tone={activeSub ? "healthy" : "neutral"}>
                <StatusDot
                  tone={activeSub ? "healthy" : "neutral"}
                  label={activeSub ? activeSub.plan.name : t("portal.noActivePlan")}
                />
              </Badge>
            </div>
            {activeSub ? (
              <span className="text-[12px] text-secondary tabular-mono">
                Expires {new Date(activeSub.subscription.expires_at).toLocaleDateString()}
              </span>
            ) : null}
          </div>

          {activeSub ? (
            <div className="space-y-3">
              {activeSub.window_5h ? <PortalWindowBar w={activeSub.window_5h} currency={currency} /> : null}
              {activeSub.window_7d ? <PortalWindowBar w={activeSub.window_7d} currency={currency} /> : null}
            </div>
          ) : (
            <div className="text-[13px] text-secondary">
              Requests bill directly from your prepaid wallet balance. Redeem a plan voucher or subscribe under Billing.
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 text-[12px]">
            {activeSub ? (
              <button
                type="button"
                disabled={optInBusy}
                onClick={onToggleWalletOptIn}
                className="inline-flex items-center gap-1.5 text-secondary hover:text-primary cursor-pointer"
                data-testid="wallet-opt-in-toggle"
              >
                <ShieldCheck
                  className={
                    activeSub.subscription.wallet_opt_in
                      ? "h-3.5 w-3.5 text-healthy"
                      : "h-3.5 w-3.5 text-tertiary"
                  }
                />
                <span>
                  {activeSub.subscription.wallet_opt_in
                    ? t("portal.autoFallback")
                    : t("portal.autoFallbackOff")}
                </span>
              </button>
            ) : (
              <span className="text-tertiary">Pay-as-you-go mode</span>
            )}
            <button
              type="button"
              onClick={() => onNavigateSection("billing")}
              className="font-medium text-accent hover:underline cursor-pointer"
            >
              {t("portal.managePlan")}
            </button>
          </div>
        </div>

        <div className="flex flex-col justify-between gap-4 p-5">
          <div className="grid grid-cols-2 gap-4">
            <div>
              <div className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                {t("portal.walletBalance")}
              </div>
              <div
                data-testid="portal-wallet-balance"
                className="mt-1 text-[18px] font-semibold tracking-[-0.02em] text-primary tabular-mono"
              >
                {formatMicroAmount(overview?.balance_micro ?? 0, currency)}
              </div>
              <div className="mt-0.5 text-[12px] text-tertiary tabular-mono">
                Held {formatMicroAmount(overview?.held_micro ?? 0, currency)}
                {(overview?.debt_micro ?? 0) > 0
                  ? ` · Debt ${formatMicroAmount(overview?.debt_micro ?? 0, currency)}`
                  : ""}
              </div>
            </div>
            <div>
              <div className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                {t("portal.todaySpend")}
              </div>
              <div className="mt-1 text-[18px] font-semibold tracking-[-0.02em] text-primary tabular-mono">
                {formatMicroAmount(overview?.today_spend_micro ?? 0, currency)}
              </div>
              <div className="mt-0.5 text-[12px] text-secondary tabular-mono">
                7d: {formatMicroAmount(overview?.seven_day_spend_micro ?? 0, currency)}
              </div>
            </div>
          </div>

          <div className="flex justify-end">
            <Button variant="secondary" size="sm" onClick={() => onNavigateSection("usage")}>
              <span>{t("portal.viewUsageLedger")}</span>
              <ArrowRight className="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>
      </Panel>

      <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.35fr)_minmax(0,1fr)]">
        <Panel className="flex flex-col justify-between p-5">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h2 className="text-[14px] font-medium text-primary">{t("portal.consumptionTitle")}</h2>
              <p className="mt-0.5 text-[12px] text-secondary">{t("portal.consumptionSubtitle")}</p>
            </div>
            <div className="text-right tabular-mono">
              <div className="font-medium text-primary">
                {formatMicroAmount(overview?.seven_day_spend_micro ?? 0, currency)}
              </div>
              <div className="text-[11px] text-tertiary">7d Total</div>
            </div>
          </div>

          <div className="mt-6 grid h-48 grid-cols-7 items-end gap-3 pt-4">
            {dailyBars.map((bar) => {
              const llmPct = Math.round((bar.llm_micro / maxDayMicro) * 100);
              const multiPct = Math.round((bar.multimodal_micro / maxDayMicro) * 100);
              return (
                <div key={bar.date} className="flex h-full flex-col items-center justify-end gap-2">
                  <div className="flex h-full w-full max-w-9 flex-col justify-end overflow-hidden rounded-t-control border border-hairline bg-canvas">
                    <div className="w-full bg-strong" style={{ height: `${multiPct}%` }} />
                    <div className="w-full bg-accent" style={{ height: `${llmPct}%` }} />
                  </div>
                  <span className="text-[11px] text-tertiary tabular-mono">{bar.date.slice(5)}</span>
                </div>
              );
            })}
          </div>
        </Panel>

        <PortalQuickConnectPanel brand={brand} sampleModel={sampleModel} />
      </div>

      <Panel>
        <PanelHeader
          title={
            <div className="flex items-center gap-2">
              <span>{t("portal.activeKeys")}</span>
              <Badge>{activeKeys.length} Active</Badge>
            </div>
          }
          action={
            <Button variant="primary" size="sm" onClick={() => onNavigateSection("keys")}>
              <Plus className="h-3.5 w-3.5" />
              <span>{t("portal.createKey")}</span>
            </Button>
          }
        />
        <div className="p-3">
          <DataTable
            columns={keyPreviewColumns}
            rows={activeKeys}
            rowKey={(r) => r.id}
            emptyMessage={t("portal.noActiveKeys")}
            className="border-0"
          />
        </div>
      </Panel>
    </>
  );
}
