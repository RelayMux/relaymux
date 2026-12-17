import { CreditCard, ExternalLink, Ticket } from "lucide-react";
import { type FormEvent, useState } from "react";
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
import { PortalSubscriptionHistory } from "./PortalSubscriptionHistory";
import { statusLabel, TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
import type { PortalOrder, PortalPlan } from "./types";

const TOPUP_PRESETS = [10, 50, 100, 500];

export function PortalBillingSection({
  currency,
  plans,
  orders,
  onReload,
}: {
  currency: string;
  plans: PortalPlan[];
  orders: PortalOrder[];
  onReload: () => Promise<void>;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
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
      sortable: true,
      sortValue: (r) => r.id,
      cell: (r) => <span className="font-medium text-arco-text-1">{r.id}</span>,
    },
    {
      key: "kind",
      header: t("portal.orderType"),
      sortable: true,
      sortValue: (r) =>
        r.kind === "plan"
          ? `${t("portal.orderPlan")} (${r.plan_id ?? ""})`
          : t("portal.orderTopup"),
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
      sortable: true,
      sortValue: (r) => statusLabel(r.status, tx),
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
    {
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
            className="inline-flex items-center gap-1 text-[14px] text-arco-primary-6 hover:underline"
          >
            <span>{t("portal.checkoutLink")}</span>
            <ExternalLink className="h-3.5 w-3.5" />
          </a>
        ) : (
          <span className="text-[12px] text-arco-text-3">--</span>
        ),
    },
  ];

  return (
    <div className="space-y-4">
      <PageHeader title={t("portal.billingRedeem")} />

      {statusMsg ? (
        <div
          data-testid="portal-billing-status"
          className="flex flex-wrap items-center justify-between gap-2 rounded-arco-medium border border-arco-success-light-2 bg-arco-success-light-1 px-3.5 py-2.5 text-[14px] text-arco-success-6"
        >
          <span>{statusMsg}</span>
          {checkoutUrl ? (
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
          className="rounded-arco-medium border border-arco-danger-light-2 bg-arco-danger-light-1 px-3.5 py-2.5 text-[14px] text-arco-danger-6"
        >
          {errorMsg}
        </div>
      ) : null}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Panel className="min-w-0">
          <PanelHeader
            title={
              <div className="flex items-center gap-2">
                <Ticket className="h-4 w-4 text-arco-primary-6" />
                <span>{t("portal.redeemTitle")}</span>
              </div>
            }
            subtitle={t("portal.redeemDesc")}
          />
          <form onSubmit={handleRedeem} className="flex flex-wrap items-end gap-2.5 p-4">
            <Input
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
          </form>
        </Panel>

        <Panel className="min-w-0">
          <PanelHeader
            title={
              <div className="flex items-center gap-2">
                <CreditCard className="h-4 w-4 text-arco-primary-6" />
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
                  className="tabular-mono"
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
        </Panel>
      </div>

      <PortalSubscriptionHistory currency={currency} refreshKey={reloadTick} />

      {plans.length > 0 ? (
        <section className="space-y-2">
          <h2 className="m-0 text-[16px] font-medium text-arco-text-1">{t("portal.plansAvailable")}</h2>
          <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
            {plans.map((p) => (
              <Panel key={`${p.id}-${p.revision}`} className="h-full min-w-0">
                <div className="flex h-full flex-col justify-between gap-4">
                  <div>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-[14px] font-semibold text-arco-text-1">{p.name}</span>
                      <Badge tone="accent" className="text-[12px]">
                        {tx("surface.planDays").replace("{days}", String(p.duration_days))}
                      </Badge>
                    </div>
                    <div className="mt-1.5 text-[20px] font-semibold text-arco-text-1 tabular-mono">
                      {formatMicroAmount(p.price_micro, currency)}
                    </div>
                    <div className="mt-3 space-y-1.5 text-[13px] text-arco-text-2">
                      {p.quota_5h_micro ? (
                        <div className="flex items-center justify-between gap-2">
                          <span>{t("docs.planWindow5h")}</span>
                          <span className="tabular-mono text-arco-text-1">
                            {formatMicroAmount(p.quota_5h_micro, currency)}
                          </span>
                        </div>
                      ) : null}
                      {p.quota_7d_micro ? (
                        <div className="flex items-center justify-between gap-2">
                          <span>{t("docs.planWindow7d")}</span>
                          <span className="tabular-mono text-arco-text-1">
                            {formatMicroAmount(p.quota_7d_micro, currency)}
                          </span>
                        </div>
                      ) : null}
                    </div>
                  </div>
                  <Button
                    variant="secondary"
                    disabled={busy}
                    onClick={() => void createOrder({ kind: "plan", plan_id: p.id })}
                  >
                    {t("portal.purchasePlan")}
                  </Button>
                </div>
              </Panel>
            ))}
          </div>
        </section>
      ) : null}

      <Panel bodyPadding="none" className="min-w-0 overflow-hidden">
        <PanelHeader title={t("portal.ordersTitle")} />
        <DataTable
          columns={orderColumns}
          rows={orders}
          rowKey={(r) => r.id}
          emptyMessage={t("portal.ordersEmpty")}
          framed={false}
          enableColumnToggle
          pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
        />
      </Panel>
    </div>
  );
}
