import { useReferenceMoney } from "@/lib/display-currency-context";
import { CreditCard, ExternalLink, Ticket } from "lucide-react";
import { type FormEvent, useRef, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { PageHeader } from "@/components/ui/pro-layout";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { cn } from "@/lib/cn";
import { PortalRemainingSubscription } from "./PortalOverviewSection";
import { PortalSubscriptionHistory } from "./PortalSubscriptionHistory";
import { statusLabel, TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
import type { PortalOrder, PortalPlan, PortalRemainingSub } from "./types";

const TOPUP_PRESETS = [10, 50, 100, 500];

export function PortalBillingSection({
  currency,
  plansEnabled,
  onlineCheckoutEnabled,
  redeemPurchaseUrl,
  activeSub,
  plans,
  orders,
  onReload,
}: {
  currency: string;
  plansEnabled: boolean;
  onlineCheckoutEnabled: boolean;
  redeemPurchaseUrl: string;
  activeSub: PortalRemainingSub | null;
  plans: PortalPlan[];
  orders: PortalOrder[];
  onReload: () => Promise<void>;
}) {
  const { t } = useI18n();
  const referenceMoney = useReferenceMoney();
  const tx = useSurfaceText();
  const redeemInput = useRef<HTMLInputElement>(null);
  const [code, setCode] = useState("");
  const [topupAmount, setTopupAmount] = useState("50");
  const [statusMsg, setStatusMsg] = useState("");
  const [errorMsg, setErrorMsg] = useState("");
  const [checkoutUrl, setCheckoutUrl] = useState("");
  const [busy, setBusy] = useState(false);
  const [reloadTick, setReloadTick] = useState(0);

  async function handleRedeem(e: FormEvent) {
    e.preventDefault();
    setErrorMsg("");
    setStatusMsg("");
    setCheckoutUrl("");
    setBusy(true);
    try {
      const res = await apiRequest<{ kind: string; amount_micro?: number; plan_id?: string }>("/api/v1/portal/redeem",
        { method: "POST", body: { code: code.trim() } },
      );
      setCode("");
      setStatusMsg(
        res.kind === "wallet"
          ? `${t("portal.redeemWalletPrefix")} ${formatMicroAmount(res.amount_micro ?? 0, currency)}`
          : `${t("portal.redeemPlanPrefix")} ${res.plan_id ?? ""}`,
      );
      setReloadTick((n) => n + 1);
      await onReload();
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : t("portal.redeemFailed"));
    } finally {
      setBusy(false);
    }
  }

  async function createOrder(payload: {
    kind: "topup" | "plan";
    amount_micro?: number;
    plan_id?: string;
  }) {
    if (!onlineCheckoutEnabled || busy) return;
    setErrorMsg("");
    setStatusMsg("");
    setCheckoutUrl("");
    setBusy(true);
    try {
      const ord = await apiRequest<PortalOrder>("/api/v1/portal/orders", {
        method: "POST",
        body: { ...payload, return_url: window.location.href },
      });
      setStatusMsg(`${t("portal.orderCreatedPrefix")} ${ord.id}`);
      setCheckoutUrl(ord.checkout_url ?? "");
      setReloadTick((n) => n + 1);
      await onReload();
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : t("portal.orderCreateFailed"));
    } finally {
      setBusy(false);
    }
  }

  const orderColumns: ColumnDef<PortalOrder>[] = [
    {
      key: "id",
      header: t("portal.orderId"),
      mono: true,
      cell: (r) => <span className="font-medium text-fg">{r.id}</span>,
    },
    {
      key: "kind",
      header: t("portal.orderType"),
      cell: (r) => (
        <Badge className="text-[12px]">
          {r.kind === "plan"
            ? `${t("portal.orderPlan")} (${r.plan_id ?? ""})`
            : t("portal.orderTopup")}
        </Badge>
      ),
    },
    {
      key: "amount",
      header: t("portal.orderAmount"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.amount_micro,
      align: "right",
      cell: (r) => formatMicroAmount(r.amount_micro, r.currency),
    },
    {
      key: "status",
      header: t("portal.orderStatus"),
      align: "right",
      cell: (r) => (
        <Badge
          tone={r.status === "paid" ? "healthy" : r.status === "pending" ? "warning" : "danger"}
          className="text-[12px]"
        >
          {statusLabel(r.status, tx)}
        </Badge>
      ),
    },
  ];
  if (onlineCheckoutEnabled) {
    orderColumns.push({
      key: "action",
      header: t("portal.orderCheckout"),
      align: "right",
      hideable: false,
      cell: (r) =>
        r.checkout_url && r.status === "pending" ? (
          <a
            href={r.checkout_url}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1 text-[14px] text-primary hover:underline"
          >
            <span>{t("portal.checkoutLink")}</span>
            <ExternalLink className="h-3.5 w-3.5" />
          </a>
        ) : (
          <span className="text-[12px] text-fg-3">--</span>
        ),
    });
  }

  return (
    <div className="space-y-4">
      <PageHeader title={t("portal.billingRedeem")} />

      {statusMsg ? (
        <div
          data-testid="portal-billing-status"
          className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-positive/20 bg-positive-bg px-3.5 py-2.5 text-[14px] text-positive-fg"
        >
          <span>{statusMsg}</span>
          {onlineCheckoutEnabled && checkoutUrl ? (
            <a
              href={checkoutUrl}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 font-medium hover:underline"
            >
              <span>{t("portal.checkoutLink")}</span>
              <ExternalLink className="h-3.5 w-3.5" />
            </a>
          ) : null}
        </div>
      ) : null}
      {errorMsg ? (
        <div
          role="alert"
          className="rounded-md border border-negative/20 bg-negative-bg px-3.5 py-2.5 text-[14px] text-negative-fg"
        >
          {errorMsg}
        </div>
      ) : null}

      <div className={cn("grid grid-cols-1 gap-4", onlineCheckoutEnabled && "lg:grid-cols-2")}>
        <Panel className="min-w-0" data-testid="portal-redeem-card">
          <PanelHeader
            title={
              <div className="flex items-center gap-2">
                <Ticket className="h-4 w-4 text-primary" />
                <span>{t("portal.redeemTitle")}</span>
              </div>
            }
            subtitle={t("portal.redeemDesc")}
          />
          <form onSubmit={handleRedeem} className="flex flex-wrap items-end gap-2.5 p-4">
            <Input
              ref={redeemInput}
              id="portal-redeem-input"
              label={t("portal.redeemCode")}
              value={code}
              onChange={(e) => setCode(e.target.value)}
              placeholder="RMX-XXXX-XXXX-XXXX-XXXX"
              containerClassName="min-w-[200px] flex-1"
              className="tabular-mono"
              required
            />
            <Button type="submit" variant="primary" disabled={busy} data-testid="portal-redeem-btn">
              {t("portal.redeemButton")}
            </Button>
            {redeemPurchaseUrl ? (
              <Button href={redeemPurchaseUrl} target="_blank" rel="noopener noreferrer" variant="secondary" data-testid="portal-buy-code-link">
                {t("portal.buyCode")}
                <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            ) : null}
          </form>
        </Panel>

        {onlineCheckoutEnabled ? <Panel className="min-w-0" data-testid="portal-online-topup">
          <PanelHeader
            title={
              <div className="flex items-center gap-2">
                <CreditCard className="h-4 w-4 text-primary" />
                <span>{t("portal.topupTitle")}</span>
              </div>
            }
            subtitle={`${t("portal.topupDesc")} (${currency || t("portal.credits")})`}
          />
          <form
            onSubmit={(e) => {
              e.preventDefault();
              const micro = Math.round(Number(topupAmount) * 1_000_000);
              if (Number.isFinite(micro) && micro > 0) {
                void createOrder({ kind: "topup", amount_micro: micro });
              }
            }}
            className="space-y-3 p-4"
          >
            <div className="flex flex-wrap items-center gap-1.5">
              {TOPUP_PRESETS.map((amount) => (
                <Button
                  key={amount}
                  size="sm"
                  variant={topupAmount === String(amount) ? "primary" : "secondary"}
                  aria-pressed={topupAmount === String(amount)}
                  onClick={() => setTopupAmount(String(amount))}
                  className="h-7 px-3 text-[12px] tabular-mono"
                >
                  {amount}
                </Button>
              ))}
            </div>
            <div className="flex flex-wrap items-end gap-2.5">
              <Input
                id="portal-topup-input"
                label={`${t("portal.topupCustomAmount")} (${currency || t("portal.credits")})`}
                type="number"
                min="1"
                step="0.01"
                value={topupAmount}
                onChange={(e) => setTopupAmount(e.target.value)}
                containerClassName="min-w-[160px] flex-1"
                className="tabular-mono"
                required
              />
              <Button type="submit" variant="secondary" disabled={busy} data-testid="portal-topup-submit">
                {t("portal.topupCheckout")}
              </Button>
            </div>
          </form>
        </Panel> : null}
      </div>

      {plansEnabled ? <PortalSubscriptionHistory currency={currency} refreshKey={reloadTick} /> : null}
      {!plansEnabled && activeSub ? <PortalRemainingSubscription activeSub={activeSub} currency={currency} /> : null}

      {plansEnabled && plans.length > 0 ? (
        <section className="space-y-3">
          <h2 className="m-0 text-[16px] font-medium text-fg">{t("portal.plansAvailable")}</h2>
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
            {plans.map((plan) => (
              <article key={`${plan.id}-${plan.revision}`} data-testid="portal-plan-card"
                className="flex min-w-0 flex-col gap-3 rounded-xl border border-border bg-card p-4">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h3 className="text-base font-semibold">{plan.name}</h3>
                  <Badge tone="accent">{tx("surface.planDays").replace("{days}", String(plan.duration_days))}</Badge>
                </div>
                <p className="text-xl font-semibold tabular-mono">{referenceMoney(plan.price_micro, currency)}</p>
                <dl className="space-y-1 text-sm text-fg-2">
                  {([[t("docs.planWindow5h"), plan.quota_5h_micro], [t("docs.planWindow7d"), plan.quota_7d_micro]] as const).map(([label, value]) => (
                    <div key={label} className="flex flex-wrap justify-between gap-x-3">
                      <dt>{label}</dt><dd className="text-fg tabular-mono">{value ? referenceMoney(value, currency) : "--"}</dd>
                    </div>
                  ))}
                </dl>
                <Button className="mt-auto w-full" variant="secondary" disabled={busy}
                  onClick={onlineCheckoutEnabled ? () => void createOrder({ kind: "plan", plan_id: plan.id }) : () => redeemInput.current?.focus()}>
                  {t(onlineCheckoutEnabled ? "portal.purchasePlan" : "portal.redeemCodeCta")}
                </Button>
              </article>
            ))}
          </div>
        </section>
      ) : null}

      {onlineCheckoutEnabled || orders.length > 0 ? <Panel bodyPadding="none" className="min-w-0 overflow-hidden" data-testid="portal-order-history">
        <PanelHeader title={t("portal.ordersTitle")} />
        <DataTable
          columns={orderColumns}
          rows={orders}
          rowKey={(r) => r.id}
          emptyMessage={t("portal.ordersEmpty")}
          framed={false}
          pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
        />
      </Panel> : null}
    </div>
  );
}
