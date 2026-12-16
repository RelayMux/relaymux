import { ExternalLink, Ticket } from "lucide-react";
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
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import type { PortalOrder, PortalPlan } from "./types";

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
  const [code, setCode] = useState("");
  const [topupAmount, setTopupAmount] = useState("20");
  const [statusMsg, setStatusMsg] = useState("");
  const [errorMsg, setErrorMsg] = useState("");
  const [busy, setBusy] = useState(false);

  async function handleRedeem(e: FormEvent) {
    e.preventDefault();
    setErrorMsg("");
    setStatusMsg("");
    setBusy(true);
    try {
      const res = await apiRequest<{
        kind: string;
        amount_micro?: number;
        plan_id?: string;
      }>("/api/v1/portal/redeem", {
        method: "POST",
        body: { code: code.trim() },
      });
      setCode("");
      setStatusMsg(
        res.kind === "wallet" && res.amount_micro
          ? `Redeemed ${formatMicroAmount(res.amount_micro, currency)} into your wallet.`
          : `Activated subscription plan ${res.plan_id ?? ""}.`,
      );
      await onReload();
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : "Unable to redeem code");
    } finally {
      setBusy(false);
    }
  }

  async function createOrder(payload: { kind: "topup" | "plan"; amount_micro?: number; plan_id?: string }) {
    setErrorMsg("");
    setStatusMsg("");
    setBusy(true);
    try {
      const ord = await apiRequest<PortalOrder>("/api/v1/portal/orders", {
        method: "POST",
        body: {
          ...payload,
          return_url: window.location.href,
        },
      });
      setStatusMsg(`Order ${ord.id} created.`);
      await onReload();
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : "Unable to create order");
    } finally {
      setBusy(false);
    }
  }

  const orderColumns: ColumnDef<PortalOrder>[] = [
    {
      key: "id",
      header: "Order ID",
      mono: true,
      cell: (r) => <span className="font-medium text-primary">{r.id}</span>,
    },
    {
      key: "kind",
      header: "Type",
      cell: (r) => <Badge>{r.kind === "plan" ? `Plan (${r.plan_id ?? ""})` : "Top-up"}</Badge>,
    },
    {
      key: "amount",
      header: "Amount",
      mono: true,
      align: "right",
      cell: (r) => formatMicroAmount(r.amount_micro, r.currency),
    },
    {
      key: "status",
      header: "Status",
      align: "right",
      cell: (r) => (
        <Badge tone={r.status === "paid" ? "healthy" : r.status === "pending" ? "warning" : "danger"}>
          {r.status}
        </Badge>
      ),
    },
    {
      key: "action",
      header: "Checkout",
      align: "right",
      cell: (r) =>
        r.checkout_url && r.status === "pending" ? (
          <a
            href={r.checkout_url}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1 text-[12px] text-accent hover:underline"
          >
            <span>Open</span>
            <ExternalLink className="h-3 w-3" />
          </a>
        ) : (
          <span className="text-[12px] text-tertiary">--</span>
        ),
    },
  ];

  return (
    <div className="space-y-5">
      {statusMsg ? (
        <div
          data-testid="portal-billing-status"
          className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy"
        >
          {statusMsg}
        </div>
      ) : null}
      {errorMsg ? (
        <div
          role="alert"
          className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger"
        >
          {errorMsg}
        </div>
      ) : null}

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <Panel className="p-5">
          <div className="flex items-center gap-2">
            <Ticket className="h-4 w-4 text-accent" />
            <h2 className="text-[14px] font-medium text-primary">Redeem Code</h2>
          </div>
          <p className="mt-1 text-[12px] text-secondary">
            Apply a wallet credit voucher or subscription activation code.
          </p>
          <form onSubmit={handleRedeem} className="mt-4 flex flex-wrap items-end gap-2.5">
            <Input
              id="portal-redeem-input"
              label="Code"
              value={code}
              onChange={(e) => setCode(e.target.value)}
              placeholder="RMX-XXXX-XXXX-XXXX-XXXX"
              containerClassName="flex-1 min-w-[200px]"
              className="tabular-mono"
              required
            />
            <Button type="submit" variant="primary" disabled={busy} data-testid="portal-redeem-btn">
              Redeem
            </Button>
          </form>
        </Panel>

        <Panel className="p-5">
          <h2 className="text-[14px] font-medium text-primary">Wallet Top-Up</h2>
          <p className="mt-1 text-[12px] text-secondary">
            Add pay-as-you-go credits via hosted checkout ({currency || "Credits"}).
          </p>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              const micro = Math.round(Number(topupAmount) * 1_000_000);
              if (micro > 0) {
                void createOrder({ kind: "topup", amount_micro: micro });
              }
            }}
            className="mt-4 flex flex-wrap items-end gap-2.5"
          >
            <Input
              id="portal-topup-input"
              label={`Amount (${currency || "Credits"})`}
              type="number"
              min="1"
              step="0.01"
              value={topupAmount}
              onChange={(e) => setTopupAmount(e.target.value)}
              containerClassName="flex-1 min-w-[160px]"
              className="tabular-mono"
              required
            />
            <Button type="submit" variant="secondary" disabled={busy}>
              Create Checkout
            </Button>
          </form>
        </Panel>
      </div>

      {plans.length > 0 ? (
        <Panel>
          <PanelHeader title="Available Subscription Plans" />
          <div className="grid grid-cols-1 gap-4 p-4 md:grid-cols-3">
            {plans.map((p) => (
              <div
                key={`${p.id}-${p.revision}`}
                className="flex flex-col justify-between gap-3 rounded-control border border-hairline bg-canvas p-4"
              >
                <div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-medium text-primary">{p.name}</span>
                    <Badge tone="accent" className="tabular-mono">
                      {p.duration_days}d
                    </Badge>
                  </div>
                  <div className="mt-1.5 text-[18px] font-semibold text-primary tabular-mono">
                    {formatMicroAmount(p.price_micro, currency)}
                  </div>
                  <div className="mt-2 space-y-0.5 text-[12px] text-secondary tabular-mono">
                    {p.quota_5h_micro ? (
                      <div>5h Window: {formatMicroAmount(p.quota_5h_micro, currency)}</div>
                    ) : null}
                    {p.quota_7d_micro ? (
                      <div>7d Window: {formatMicroAmount(p.quota_7d_micro, currency)}</div>
                    ) : null}
                  </div>
                </div>
                <Button
                  size="sm"
                  variant="secondary"
                  disabled={busy}
                  onClick={() => void createOrder({ kind: "plan", plan_id: p.id })}
                >
                  Purchase Plan
                </Button>
              </div>
            ))}
          </div>
        </Panel>
      ) : null}

      <Panel>
        <PanelHeader title="Order History" />
        <div className="p-3">
          <DataTable
            columns={orderColumns}
            rows={orders}
            rowKey={(r) => r.id}
            emptyMessage="No checkout orders yet."
            className="border-0"
          />
        </div>
      </Panel>
    </div>
  );
}
