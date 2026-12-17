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
      const res = await apiRequest<{ kind: string; amount_micro?: number; plan_id?: string }>(
        "/api/v1/portal/redeem",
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
      cell: (r) => <span className="font-medium text-primary">{r.id}</span>,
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
            className="inline-flex items-center gap-1 text-[14px] text-accent hover:underline"
          >
            <span>{t("portal.checkoutLink")}</span>
            <ExternalLink className="h-3.5 w-3.5" />
          </a>
        ) : (
          <span className="text-[12px] text-tertiary">--</span>
        ),
    },
  ];

  return (
    <div className="space-y-6">
      <header className="min-w-0">
        <h1 className="text-[24px] font-semibold tracking-[-0.02em] text-primary">{t("portal.billingRedeem")}</h1>
      </header>

      {statusMsg ? (
        <div
          data-testid="portal-billing-status"
          className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-healthy-border bg-healthy-bg px-3.5 py-2.5 text-[14px] text-healthy"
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
          className="rounded-control border border-danger-border bg-danger-bg px-3.5 py-2.5 text-[14px] text-danger"
        >
          {errorMsg}
        </div>
      ) : null}

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <Panel className="p-5">
          <div className="flex items-center gap-2">
            <Ticket className="h-4 w-4 text-accent" />
            <h2 className="text-[16px] font-semibold text-primary">{t("portal.redeemTitle")}</h2>
          </div>
          <p className="mt-1 text-[14px] text-secondary">{t("portal.redeemDesc")}</p>
          <form onSubmit={handleRedeem} className="mt-4 flex flex-wrap items-end gap-2.5">
            <Input
              id="portal-redeem-input"
              label={t("portal.redeemCode")}
              value={code}
              onChange={(e) => setCode(e.target.value)}
              placeholder="RMX-XXXX-XXXX-XXXX-XXXX"
              containerClassName="flex-1 min-w-[200px]"
              className="tabular-mono"
              required
            />
            <Button type="submit" variant="primary" disabled={busy} data-testid="portal-redeem-btn">
              {t("portal.redeemButton")}
            </Button>
          </form>
        </Panel>

        <Panel className="p-5">
          <div className="flex items-center gap-2">
            <CreditCard className="h-4 w-4 text-accent" />
            <h2 className="text-[16px] font-semibold text-primary">{t("portal.topupTitle")}</h2>
          </div>
          <p className="mt-1 text-[14px] text-secondary">
            {t("portal.topupDesc")} ({currency || t("portal.credits")})
          </p>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              const micro = Math.round(Number(topupAmount) * 1_000_000);
              if (Number.isFinite(micro) && micro > 0) {
                void createOrder({ kind: "topup", amount_micro: micro });
              }
            }}
            className="mt-4 space-y-3"
          >
            <div className="flex flex-wrap items-center gap-1.5">
              {TOPUP_PRESETS.map((amount) => (
                <Button
                  key={amount}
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
                containerClassName="flex-1 min-w-[160px]"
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
        <Panel>
          <PanelHeader
            title={<h2 className="text-[16px] font-semibold text-primary">{t("portal.plansAvailable")}</h2>}
          />
          <div className="grid grid-cols-1 gap-4 p-5 md:grid-cols-3">
            {plans.map((p) => (
              <div
                key={`${p.id}-${p.revision}`}
                className="flex flex-col justify-between gap-4 rounded-control border border-hairline bg-canvas p-5"
              >
                <div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[14px] font-medium text-primary">{p.name}</span>
                    <Badge tone="accent" className="text-[12px]">
                      {tx("surface.planDays").replace("{days}", String(p.duration_days))}
                    </Badge>
                  </div>
                  <div className="mt-1.5 text-[18px] font-semibold text-primary tabular-mono">
                    {formatMicroAmount(p.price_micro, currency)}
                  </div>
                  <div className="mt-2 space-y-1 text-[14px] text-secondary">
                    {p.quota_5h_micro ? (
                      <div>
                        {t("docs.planWindow5h")}:{" "}
                        <span className="tabular-mono text-primary">
                          {formatMicroAmount(p.quota_5h_micro, currency)}
                        </span>
                      </div>
                    ) : null}
                    {p.quota_7d_micro ? (
                      <div>
                        {t("docs.planWindow7d")}:{" "}
                        <span className="tabular-mono text-primary">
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
            ))}
          </div>
        </Panel>
      ) : null}

      <Panel>
        <PanelHeader
          title={<h2 className="text-[16px] font-semibold text-primary">{t("portal.ordersTitle")}</h2>}
        />
        <div className="p-5">
          <DataTable
            columns={orderColumns}
            rows={orders}
            rowKey={(r) => r.id}
            emptyMessage={t("portal.ordersEmpty")}
            framed={false}
            enableColumnToggle
            pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
          />
        </div>
      </Panel>
    </div>
  );
}
