import { Activity, ArrowRight, KeyRound, Plus, ShieldCheck, TrendingUp, Wallet } from "lucide-react";
import {
  Badge,
  Button,
  DataTable,
  KpiCard,
  Panel,
  PanelHeader,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { PageHeader } from "@/components/ui/pro-layout";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";

import { useReferenceMoney } from "@/lib/display-currency-context";
import type { BrandConfig } from "@/lib/brand";
import { PortalModelShare } from "./PortalModelShare";
import { PortalQuickConnectPanel } from "./PortalQuickConnectPanel";
import { PortalSpendChart } from "./PortalSpendChart";
import { PortalWindowBar } from "./PortalWindowBar";
import { statusLabel, TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
import type { PortalWorkspaceModel } from "./portal-workspace";
import type {
  PortalActiveSub,
  PortalApiKey,
  PortalOverview,
  PortalRemainingSub,
} from "./types";

export function PortalRemainingSubscription({
  activeSub,
  activeSubs,
  currency,
}: {
  activeSub: PortalRemainingSub;
  activeSubs?: PortalRemainingSub[];
  currency: string;
}) {
  const { t } = useI18n();
  const list = activeSubs && activeSubs.length > 0 ? activeSubs : [activeSub];
  return (
    <Panel className="min-w-0" bodyPadding="default">
      <div className="space-y-4">
        {list.map((item, idx) => (
          <div key={item.plan?.id ? `${item.plan.id}-${idx}` : idx} className={idx > 0 ? "space-y-3 border-t border-border pt-4" : "space-y-3"}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="m-0 text-[14px] font-medium text-fg">
                {item.plan?.name || t("portal.activePlan")}
              </h2>
              <span className="text-[12px] text-fg-3">
                {t("portal.expires")}{" "}
                <span className="tabular-mono text-fg-2">
                  {new Date(item.subscription.expires_at).toLocaleDateString()}
                </span>
              </span>
            </div>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              {item.window_total ? <PortalWindowBar w={item.window_total} currency={currency} unit={item.plan?.quota_unit} /> : null}
              {item.window_5h ? <PortalWindowBar w={item.window_5h} currency={currency} unit={item.plan?.quota_unit} /> : null}
              {item.window_7d ? <PortalWindowBar w={item.window_7d} currency={currency} unit={item.plan?.quota_unit} /> : null}
            </div>
          </div>
        ))}
      </div>
    </Panel>
  );
}

export function PortalOverviewSection({
  brand,
  overview,
  currency,
  plansEnabled,
  activeSub,
  activeSubs,
  activeKeys,
  models,
  optInBusy,
  onToggleWalletOptIn,
  onNavigateSection,
}: {
  brand: BrandConfig;
  overview: PortalOverview | null;
  currency: string;
  plansEnabled: boolean;
  activeSub: PortalActiveSub | null;
  activeSubs?: PortalActiveSub[];
  activeKeys: PortalApiKey[];
  models: PortalWorkspaceModel[];
  optInBusy: boolean;
  onToggleWalletOptIn: () => void;
  onNavigateSection: (section: "keys" | "usage" | "billing") => void;
}) {
  const { t } = useI18n();
  const referenceMoney = useReferenceMoney();
  const tx = useSurfaceText();
  const sampleModel = models.find((m) => m.available !== false)?.id ?? models[0]?.id ?? "gpt-5.2";
  const heldMicro = overview?.held_micro ?? 0;
  const debtMicro = overview?.debt_micro ?? 0;
  const subsList = activeSubs && activeSubs.length > 0 ? activeSubs : activeSub ? [activeSub] : [];

  const keyPreviewColumns: ColumnDef<PortalApiKey>[] = [
    {
      key: "name",
      header: t("portal.colName"),
      sortable: true,
      sortValue: (r) => r.name || t("portal.untitled"),
      cell: (r) => <span className="font-medium text-fg">{r.name || t("portal.untitled")}</span>,
    },
    {
      key: "prefix",
      header: t("portal.colKeyPrefix"),
      sortable: true,
      sortValue: (r) => r.key_prefix,
      cell: (r) => <span className="text-fg-2 tabular-mono">{r.key_prefix}...</span>,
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
            <span className="tabular-mono">{referenceMoney(r.spent_micro, currency)}</span>
            <span className="text-fg-3"> / </span>
            <span className="tabular-mono">{referenceMoney(r.budget_micro, currency)}</span>
          </span>
        ) : (
          <span className="tabular-mono">{referenceMoney(r.spent_micro, currency)}</span>
        ),
    },
    {
      key: "status",
      header: t("common.status"),
      align: "right",
      cell: (r) => {
        const tone = r.status === "active" ? "healthy" : "neutral";
        return <StatusDot tone={tone} label={statusLabel(r.status, tx)} />;
      },
    },
  ];

  return (
    <div className="space-y-4">
      <PageHeader
        title={t("portal.overview")}
        actions={
          <Button variant="primary" onClick={() => onNavigateSection("keys")}>
            <Plus className="h-4 w-4" />
            <span>{t("portal.createKey")}</span>
          </Button>
        }
      />

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <KpiCard surface="card"
          icon={<Wallet className="h-4 w-4" />}
          iconTone="accent"
          label={t("portal.walletBalance")}
          value={
            <span data-testid="portal-wallet-balance">
              {referenceMoney(overview?.balance_micro_exact ?? overview?.balance_micro ?? 0, currency)}
            </span>
          }
          meta={
            <>
              {t("portal.held")}{" "}
              <span className="tabular-nums">{referenceMoney(heldMicro, currency)}</span>
              {debtMicro > 0 ? (
                <>
                  {" · "}
                  {t("portal.debt")}{" "}
                  <span className="tabular-nums">{referenceMoney(debtMicro, currency)}</span>
                </>
              ) : null}
            </>
          }
        />
        <KpiCard surface="card"
          icon={<Activity className="h-4 w-4" />}
          iconTone="healthy"
          label={t("portal.todaySpend")}
          value={referenceMoney(overview?.today_spend_micro ?? 0, currency)}
        />
        <KpiCard surface="card"
          icon={<TrendingUp className="h-4 w-4" />}
          iconTone="accent"
          label={t("portal.chartTotal")}
          value={referenceMoney(overview?.seven_day_spend_micro ?? 0, currency)}
        />
        <KpiCard surface="card"
          icon={<KeyRound className="h-4 w-4" />}
          iconTone="neutral"
          label={t("portal.activeKeys")}
          value={activeKeys.length.toLocaleString()}
        />
      </div>

      {!plansEnabled && activeSub ? <PortalRemainingSubscription activeSub={activeSub} activeSubs={subsList} currency={currency} /> : null}
      {plansEnabled && <Panel className="min-w-0" bodyPadding="default">
        <div className="flex flex-col gap-4">
          {subsList.length > 0 ? (
            subsList.map((item, idx) => (
              <div key={item.subscription.id} className={idx > 0 ? "flex flex-col gap-3 border-t border-border pt-4" : "flex flex-col gap-3"}>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2.5">
                    {idx === 0 ? (
                      <span className="text-[12px] font-medium uppercase tracking-[0.06em] text-fg-3">
                        {t("portal.activePlan")}
                      </span>
                    ) : null}
                    <Badge tone="healthy" className="text-[12px]">
                      <StatusDot tone="healthy" label={item.plan.name} />
                    </Badge>
                    {item.plan.quota_unit === "tokens" ? (
                      <Badge tone="accent" className="text-[11px]">{t("docs.planUnitTokens")}</Badge>
                    ) : item.plan.quota_unit === "requests" ? (
                      <Badge tone="accent" className="text-[11px]">{t("docs.planUnitRequests")}</Badge>
                    ) : null}
                  </div>
                  <span className="text-[12px] text-fg-3">
                    {t("portal.expires")}{" "}
                    <span className="tabular-mono text-fg-2">
                      {new Date(item.subscription.expires_at).toLocaleDateString()}
                    </span>
                  </span>
                </div>
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  {item.window_total ? <PortalWindowBar w={item.window_total} currency={currency} unit={item.plan.quota_unit} /> : null}
                  {item.window_5h ? <PortalWindowBar w={item.window_5h} currency={currency} unit={item.plan.quota_unit} /> : null}
                  {item.window_7d ? <PortalWindowBar w={item.window_7d} currency={currency} unit={item.plan.quota_unit} /> : null}
                </div>
              </div>
            ))
          ) : (
            <>
              <div className="flex flex-wrap items-center gap-2.5">
                <span className="text-[12px] font-medium uppercase tracking-[0.06em] text-fg-3">
                  {t("portal.activePlan")}
                </span>
                <Badge tone="neutral" className="text-[12px]">
                  <StatusDot tone="neutral" label={t("portal.noActivePlan")} />
                </Badge>
              </div>
              <p className="m-0 text-[14px] leading-6 text-fg-2">{t("portal.paygDescription")}</p>
            </>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3">
            {activeSub ? (
              <Button
                variant="ghost"
                size="sm"
                disabled={optInBusy}
                onClick={onToggleWalletOptIn}
                data-testid="wallet-opt-in-toggle"
              >
                <ShieldCheck
                  className={
                    activeSub.subscription.wallet_opt_in
                      ? "h-3.5 w-3.5 text-positive-fg"
                      : "h-3.5 w-3.5 text-fg-3"
                  }
                />
                <span>
                  {activeSub.subscription.wallet_opt_in
                    ? t("portal.autoFallback")
                    : t("portal.autoFallbackOff")}
                </span>
              </Button>
            ) : (
              <span className="inline-flex h-8 items-center text-[12px] text-fg-3">
                {t("portal.paygMode")}
              </span>
            )}
            <Button
              variant="secondary"
              size="sm"
              onClick={() => onNavigateSection("billing")}
            >
              <span>{t("portal.managePlan")}</span>
              <ArrowRight className="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>
      </Panel>}

      <div className="grid grid-cols-1 gap-4 xl:grid-cols-[minmax(0,1.35fr)_minmax(0,1fr)]">
        <PortalSpendChart daily={overview?.daily_usage ?? []} currency={currency} />
        <PortalQuickConnectPanel brand={brand} sampleModel={sampleModel} />
      </div>

      <Panel bodyPadding="none" className="min-w-0 overflow-hidden">
        <PanelHeader
          title={
            <div className="flex items-center gap-2">
              <span>{t("portal.activeKeys")}</span>
              <Badge className="text-[12px]">
                <span className="tabular-mono">{activeKeys.length}</span> {t("portal.activeLabel")}
              </Badge>
            </div>
          }
        />
        <DataTable
          columns={keyPreviewColumns}
          rows={activeKeys}
          rowKey={(r) => r.id}
          emptyMessage={t("portal.noActiveKeys")}
          framed={false}
          pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
        />
      </Panel>

      <PortalModelShare currency={currency} />
    </div>
  );
}
