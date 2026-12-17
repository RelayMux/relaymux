import { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Modal,
  Pagination,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import type {
  AdminOrderRow,
  AdminSubscriptionRow,
  AdminWindowUsage,
} from "./types";

const PAGE_LIMIT = 50;

function WindowMini({
  label,
  w,
  currency,
}: {
  label: string;
  w?: AdminWindowUsage;
  currency: string;
}) {
  if (!w) return null;
  const used = w.used_micro + w.held_micro;
  const pct = w.limit_micro > 0 ? Math.min(100, Math.round((used * 1000) / w.limit_micro) / 10) : 0;
  return (
    <div className="min-w-[140px]">
      <div className="flex justify-between gap-2 text-[11px] text-secondary tabular-mono">
        <span>{label} {pct.toFixed(1)}%</span>
        <span className="text-tertiary">
          {formatMicroAmount(used, currency)} / {formatMicroAmount(w.limit_micro, currency)}
        </span>
      </div>
      <div className="mt-1 h-1.5 w-full overflow-hidden rounded-full bg-elevated">
        <div className="h-full bg-accent" style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

export function BillingSubsOrdersPanel({
  mode,
  currency,
}: {
  mode: "subscriptions" | "orders";
  currency: string;
}) {
  const [status, setStatus] = useState("all");
  const [userId, setUserId] = useState("");
  const [planId, setPlanId] = useState("");
  const [kind, setKind] = useState("all");
  const [offset, setOffset] = useState(0);
  const [total, setTotal] = useState(0);
  const [subs, setSubs] = useState<AdminSubscriptionRow[]>([]);
  const [orders, setOrders] = useState<AdminOrderRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [extendTarget, setExtendTarget] = useState<AdminSubscriptionRow | null>(null);
  const [extendDays, setExtendDays] = useState("30");

  const load = useCallback(async () => {
    setLoading(true);
    setErrMsg("");
    try {
      const qs = new URLSearchParams({
        limit: String(PAGE_LIMIT),
        offset: String(offset),
      });
      if (userId.trim()) qs.set("user_id", userId.trim());
      if (status !== "all") qs.set("status", status);
      if (mode === "subscriptions") {
        if (planId.trim()) qs.set("plan_id", planId.trim());
        const res = await apiRequest<{ total: number; data: AdminSubscriptionRow[] }>(
          `/api/v1/admin/subscriptions?${qs.toString()}`,
        );
        setSubs(res.data ?? []);
        setTotal(res.total ?? 0);
      } else {
        if (kind !== "all") qs.set("kind", kind);
        const res = await apiRequest<{ total: number; data: AdminOrderRow[] }>(
          `/api/v1/admin/orders?${qs.toString()}`,
        );
        setOrders(res.data ?? []);
        setTotal(res.total ?? 0);
      }
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : `Failed to load ${mode}`);
    } finally {
      setLoading(false);
    }
  }, [mode, offset, status, userId, planId, kind]);

  useEffect(() => {
    void load();
  }, [load]);

  function applyFilter<T>(setter: (value: T) => void, value: T) {
    setter(value);
    setOffset(0);
  }

  async function runAction(id: string, suffix: string, body: unknown, doneMsg: string) {
    setErrMsg("");
    setMsg("");
    setBusy(true);
    try {
      await apiRequest(`/api/v1/admin/subscriptions/${encodeURIComponent(id)}/${suffix}`, {
        method: "POST",
        body,
      });
      setMsg(doneMsg);
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : `Failed to ${suffix}`);
    } finally {
      setBusy(false);
    }
  }

  async function handleExtend() {
    if (!extendTarget) return;
    const days = Number(extendDays);
    if (!Number.isFinite(days) || days < 1) {
      setErrMsg("Extend days must be at least 1.");
      return;
    }
    await runAction(extendTarget.id, "extend", { extend_days: Math.trunc(days) }, `Subscription extended by ${Math.trunc(days)} day(s).`);
    setExtendTarget(null);
  }

  const subCols: ColumnDef<AdminSubscriptionRow>[] = [
    { key: "user", header: "User", mono: true, cell: (r) => <span className="text-[12px] text-primary">{r.user_email || r.user_id}</span> },
    { key: "plan", header: "Plan", cell: (r) => <span className="font-medium text-primary">{r.plan_name || r.plan_id} <span className="text-tertiary tabular-mono">v{r.plan_revision}</span></span> },
    { key: "status", header: "Status", cell: (r) => <Badge tone={r.status === "active" ? "healthy" : "neutral"}>{r.status}</Badge> },
    { key: "expires", header: "Expires", mono: true, cell: (r) => (r.expires_at ? new Date(r.expires_at).toLocaleDateString() : "--") },
    { key: "windows", header: "5h / 7d Windows", cell: (r) => (
      r.window_5h || r.window_7d ? (
        <div className="space-y-1.5">
          <WindowMini label="5h" w={r.window_5h} currency={currency} />
          <WindowMini label="7d" w={r.window_7d} currency={currency} />
        </div>
      ) : <span className="text-[12px] text-tertiary">--</span>
    ) },
    { key: "actions", header: "Actions", align: "right", cell: (r) => (
      <div className="flex justify-end gap-1">
        <Button size="sm" variant="secondary" disabled={busy} onClick={() => { setExtendTarget(r); setExtendDays("30"); }}>Extend</Button>
        <Button size="sm" variant="secondary" disabled={busy} onClick={() => void runAction(r.id, "reset-quota", {}, "Subscription quota windows reset.")}>Reset Quota</Button>
        <Button size="sm" variant="ghost" disabled={busy} onClick={() => void runAction(r.id, "revoke", {}, "Subscription revoked.")}>Revoke</Button>
      </div>
    ) },
  ];

  const orderCols: ColumnDef<AdminOrderRow>[] = [
    { key: "id", header: "Order ID", mono: true, cell: (r) => <span className="font-medium text-primary">{r.id}</span> },
    { key: "user", header: "User", mono: true, cell: (r) => <span className="text-[12px] text-secondary">{r.user_email || r.user_id}</span> },
    { key: "kind", header: "Kind", cell: (r) => <Badge tone={r.kind === "plan" ? "accent" : "neutral"}>{r.kind}</Badge> },
    { key: "plan", header: "Plan", mono: true, cell: (r) => (r.plan_id ? `${r.plan_id}${r.plan_revision ? ` v${r.plan_revision}` : ""}` : "--") },
    { key: "amount", header: "Amount", mono: true, align: "right", cell: (r) => formatMicroAmount(r.amount_micro, r.currency || currency) },
    { key: "status", header: "Status", cell: (r) => <Badge tone={r.status === "paid" ? "healthy" : r.status === "pending" ? "warning" : "neutral"}>{r.status}</Badge> },
    { key: "paymux", header: "Paymux Ref", mono: true, cell: (r) => <span className="text-[12px] text-secondary">{r.paymux_order_id || "--"}</span> },
    { key: "created", header: "Created", mono: true, align: "right", cell: (r) => new Date(r.created_at).toLocaleString() },
    { key: "paid", header: "Paid", mono: true, align: "right", cell: (r) => (r.paid_at ? new Date(r.paid_at).toLocaleString() : "--") },
  ];

  const statusOptions =
    mode === "subscriptions"
      ? ["active", "expired", "revoked", "cancelled"]
      : ["pending", "paid", "failed", "cancelled", "expired"];

  return (
    <div className="space-y-4">
      {msg ? <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy">{msg}</div> : null}
      {errMsg ? <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">{errMsg}</div> : null}

      <Panel data-testid={mode === "subscriptions" ? "billing-subs-panel" : "billing-orders-panel"}>
        <PanelHeader
          title={mode === "subscriptions" ? "Subscriptions" : "Orders"}
          action={<span className="text-[12px] text-tertiary tabular-mono">{total.toLocaleString()} records</span>}
        />
        <div className="grid grid-cols-2 gap-3 border-b border-hairline p-3 md:grid-cols-4">
          <div className="flex flex-col gap-1.5">
            <label htmlFor={`billing-${mode}-status`} className="text-[12px] font-medium text-secondary">Status</label>
            <select
              id={`billing-${mode}-status`}
              value={status}
              onChange={(e) => applyFilter(setStatus, e.target.value)}
              className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
            >
              <option value="all">All</option>
              {statusOptions.map((s) => <option key={s} value={s}>{s}</option>)}
            </select>
          </div>
          <Input label="User ID" value={userId} onChange={(e) => applyFilter(setUserId, e.target.value)} placeholder="user id" className="tabular-mono" />
          {mode === "subscriptions" ? (
            <Input label="Plan ID" value={planId} onChange={(e) => applyFilter(setPlanId, e.target.value)} placeholder="plan id" className="tabular-mono" />
          ) : (
            <div className="flex flex-col gap-1.5">
              <label htmlFor="billing-orders-kind" className="text-[12px] font-medium text-secondary">Kind</label>
              <select
                id="billing-orders-kind"
                value={kind}
                onChange={(e) => applyFilter(setKind, e.target.value)}
                className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
              >
                <option value="all">All</option>
                <option value="plan">plan</option>
                <option value="topup">topup</option>
              </select>
            </div>
          )}
        </div>
        <div className="overflow-x-auto p-3">
          {mode === "subscriptions" ? (
            <DataTable columns={subCols} rows={subs} rowKey={(r) => r.id} emptyMessage={loading ? "Loading..." : "No subscriptions match the filters."} className="border-0" />
          ) : (
            <DataTable columns={orderCols} rows={orders} rowKey={(r) => r.id} emptyMessage={loading ? "Loading..." : "No orders match the filters."} className="border-0" />
          )}
        </div>
        <Pagination page={Math.floor(offset / PAGE_LIMIT) + 1} pageSize={PAGE_LIMIT} total={total} onPageChange={(p) => setOffset((p - 1) * PAGE_LIMIT)} />
      </Panel>

      <Modal
        open={Boolean(extendTarget)}
        onOpenChange={(open) => { if (!open) setExtendTarget(null); }}
        title="Extend Subscription"
        description={extendTarget ? `${extendTarget.user_email} · ${extendTarget.plan_name}` : undefined}
        footer={
          <>
            <Button variant="ghost" onClick={() => setExtendTarget(null)}>Cancel</Button>
            <Button variant="primary" disabled={busy} onClick={() => void handleExtend()}>Extend Subscription</Button>
          </>
        }
      >
        <Input label="Extend Days" type="number" min="1" value={extendDays} onChange={(e) => setExtendDays(e.target.value)} className="tabular-mono" />
      </Modal>
    </div>
  );
}
