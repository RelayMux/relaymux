import { ArrowRight, Plus, ShieldCheck } from "lucide-react";
import { Badge, Button, DataTable, Panel, PanelHeader, StatusDot, type ColumnDef } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { formatMicroAmount } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { PortalAnnouncementsBanner } from "./PortalAnnouncementsBanner";
import { PortalModelShare } from "./PortalModelShare";
import { PortalQuickConnectPanel } from "./PortalQuickConnectPanel";
import { PortalSpendChart } from "./PortalSpendChart";
import { PortalWindowBar } from "./PortalWindowBar";
import { statusLabel, TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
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
  const tx = useSurfaceText();
  const sampleModel = models[0]?.id ?? "gpt-5.2";

  const keyPreviewColumns: ColumnDef<PortalApiKey>[] = [
    {
      key: "name",
      header: t("portal.colName"),
      sortable: true,
      sortValue: (r) => r.name || t("portal.untitled"),
      cell: (r) => <span className="font-medium text-primary">{r.name || t("portal.untitled")}</span>,
    },
    {
      key: "prefix",
      header: t("portal.colKeyPrefix"),
      sortable: true,
      sortValue: (r) => r.key_prefix,
      cell: (r) => <span className="text-secondary tabular-mono">{r.key_prefix}...</span>,
    },
    {
      key: "budget",
      header: t("portal.colSpendCap"),
      sortable: true,
      sortValue: (r) => r.spent_micro,
      align: "right",
      cell: (r) =>
        r.budget_micro !== null ? (
          <span className="whitespace-nowrap">
            <span className="tabular-mono">{formatMicroAmount(r.spent_micro, currency)}</span>
            <span className="text-tertiary"> / </span>
            <span className="tabular-mono">{formatMicroAmount(r.budget_micro, currency)}</span>
          </span>
        ) : (
          <span className="tabular-mono">{formatMicroAmount(r.spent_micro, currency)}</span>
        ),
    },
    {
      key: "status",
      header: t("common.status"),
      sortable: true,
      sortValue: (r) => statusLabel(r.status, tx),
      align: "right",
      cell: (r) => {
        const tone = r.status === "active" ? "healthy" : "neutral";
        return (
          <Badge tone={tone} className="text-[12px]">
            <StatusDot tone={tone} label={statusLabel(r.status, tx)} />
          </Badge>
        );
      },
    },
  ];

  return (
    <div className="space-y-6">
      <header className="min-w-0">
        <h1 className="text-[24px] font-semibold tracking-[-0.02em] text-primary">{t("portal.overview")}</h1>
        <p className="mt-1 text-[14px] text-secondary">{tx("surface.overviewSubtitle")}</p>
      </header>

      <PortalAnnouncementsBanner />

      <Panel className="grid grid-cols-1 divide-y divide-hairline overflow-hidden lg:grid-cols-[minmax(0,1.55fr)_minmax(0,1fr)] lg:divide-x lg:divide-y-0">
        <div className="flex flex-col justify-between gap-5 p-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2.5">
              <span className="text-[12px] font-medium uppercase tracking-[0.06em] text-tertiary">
                {t("portal.activePlan")}
              </span>
              <Badge tone={activeSub ? "healthy" : "neutral"} className="text-[12px]">
                <StatusDot
                  tone={activeSub ? "healthy" : "neutral"}
                  label={activeSub ? activeSub.plan.name : t("portal.noActivePlan")}
                />
              </Badge>
            </div>
            {activeSub ? (
              <span className="text-[12px] text-secondary">
                {t("portal.expires")} {new Date(activeSub.subscription.expires_at).toLocaleDateString()}
              </span>
            ) : null}
          </div>

          {activeSub ? (
            <div className="space-y-4">
              {activeSub.window_5h ? <PortalWindowBar w={activeSub.window_5h} currency={currency} /> : null}
              {activeSub.window_7d ? <PortalWindowBar w={activeSub.window_7d} currency={currency} /> : null}
            </div>
          ) : (
            <div className="text-[14px] text-secondary">
              {t("portal.paygDescription")}
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 text-[12px]">
            {activeSub ? (
              <button
                type="button"
                disabled={optInBusy}
                onClick={onToggleWalletOptIn}
                className="inline-flex h-9 items-center gap-1.5 text-secondary hover:text-primary disabled:opacity-50 cursor-pointer"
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
              <span className="inline-flex h-9 items-center text-tertiary">{t("portal.paygMode")}</span>
            )}
            <button
              type="button"
              onClick={() => onNavigateSection("billing")}
              className="inline-flex h-9 items-center font-medium text-accent hover:underline cursor-pointer"
            >
              {t("portal.managePlan")}
            </button>
          </div>
        </div>

        <div className="flex flex-col justify-between gap-5 p-5">
          <div className="grid grid-cols-2 gap-5">
            <div className="min-w-0">
              <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-tertiary">
                {t("portal.walletBalance")}
              </div>
              <div
                data-testid="portal-wallet-balance"
                className="mt-1 text-[20px] font-semibold tracking-[-0.02em] text-primary tabular-mono"
              >
                {formatMicroAmount(overview?.balance_micro ?? 0, currency)}
              </div>
              <div className="mt-1 text-[12px] text-tertiary">
                {t("portal.held")}{" "}
                <span className="tabular-mono">{formatMicroAmount(overview?.held_micro ?? 0, currency)}</span>
                {(overview?.debt_micro ?? 0) > 0 ? (
                  <>
                    {" · "}
                    {t("portal.debt")}{" "}
                    <span className="tabular-mono">{formatMicroAmount(overview?.debt_micro ?? 0, currency)}</span>
                  </>
                ) : null}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-tertiary">
                {t("portal.todaySpend")}
              </div>
              <div className="mt-1 text-[20px] font-semibold tracking-[-0.02em] text-primary tabular-mono">
                {formatMicroAmount(overview?.today_spend_micro ?? 0, currency)}
              </div>
              <div className="mt-1 text-[12px] text-secondary">
                {t("portal.sevenDayPrefix")}{" "}
                <span className="tabular-mono">{formatMicroAmount(overview?.seven_day_spend_micro ?? 0, currency)}</span>
              </div>
            </div>
          </div>

          <div className="flex justify-end">
            <Button variant="secondary" onClick={() => onNavigateSection("usage")}>
              <span>{t("portal.viewUsageLedger")}</span>
              <ArrowRight className="h-4 w-4" />
            </Button>
          </div>
        </div>
      </Panel>

      <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.35fr)_minmax(0,1fr)]">
        <PortalSpendChart daily={overview?.daily_usage ?? []} currency={currency} />
        <PortalQuickConnectPanel brand={brand} sampleModel={sampleModel} />
      </div>

      <PortalModelShare currency={currency} />

      <Panel>
        <PanelHeader
          title={
            <div className="flex items-center gap-2">
              <h2 className="text-[16px] font-semibold text-primary">{t("portal.activeKeys")}</h2>
              <Badge className="text-[12px]">
                {activeKeys.length} {t("portal.activeLabel")}
              </Badge>
            </div>
          }
          action={
            <Button variant="primary" onClick={() => onNavigateSection("keys")}>
              <Plus className="h-4 w-4" />
              <span>{t("portal.createKey")}</span>
            </Button>
          }
        />
        <div className="p-5">
          <DataTable
            columns={keyPreviewColumns}
            rows={activeKeys}
            rowKey={(r) => r.id}
            emptyMessage={t("portal.noActiveKeys")}
            framed={false}
            enableColumnToggle
            pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
          />
        </div>
      </Panel>
    </div>
  );
}
