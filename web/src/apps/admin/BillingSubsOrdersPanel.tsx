import { useReferenceMoney } from "@/lib/display-currency-context";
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
import { Select, SelectOption } from "@/components/ui/form-controls";
import { useI18n } from "@/i18n";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { formatQuotaAmount } from "@/lib/quota";
import { adminEnumLabel } from "./adminEnums";
import { useStableCommerceText } from "./commerceI18n";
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
  unit,
}: {
  label: string;
  w?: AdminWindowUsage;
  currency: string;
  unit?: string;
}) {
  const { locale } = useI18n();
  const referenceMoney = useReferenceMoney();
  if (!w) return null;
  const effectiveUnit = w.quota_unit || unit || "money";
  const used = w.used_micro + w.held_micro;
  const pct = w.limit_micro > 0 ? Math.min(100, Math.round((used * 1000) / w.limit_micro) / 10) : 0;
  return (
    <div className="min-w-[140px]">
      <div className="flex justify-between gap-2 text-[12px] text-fg-2 tabular-mono">
        <span>{label} {pct.toFixed(1)}%</span>
        <span className="text-fg-2">
          {formatQuotaAmount(used, effectiveUnit, currency, referenceMoney, locale)} / {formatQuotaAmount(w.limit_micro, effectiveUnit, currency, referenceMoney, locale)}
        </span>
      </div>
      <div className="mt-1 h-1.5 w-full overflow-hidden rounded-xl bg-selected">
        <div className="h-full bg-primary" style={{ width: `${pct}%` }} />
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
  const ta = useStableCommerceText();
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
  const [extendErr, setExtendErr] = useState("");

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
      setErrMsg(
        err instanceof ApiError
          ? err.message
          : mode === "subscriptions"
            ? ta("billingSubsLoadFailed")
            : ta("billingOrdersLoadFailed"),
      );
    } finally {
      setLoading(false);
    }
  }, [mode, offset, status, userId, planId, kind, ta]);

  useEffect(() => {
    void load();
  }, [load]);

  function applyFilter<T>(setter: (value: T) => void, value: T) {
    setter(value);
    setOffset(0);
  }

  async function runAction(id: string, suffix: string, body: unknown, doneMsg: string): Promise<string | null> {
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
      return null;
    } catch (err) {
      const message = err instanceof ApiError ? err.message : ta("billingActionFailed").replace("{action}", suffix);
      setErrMsg(message);
      return message;
    } finally {
      setBusy(false);
    }
  }

  function closeExtendModal() {
    if (busy) return;
    setExtendTarget(null);
    setExtendDays("30");
    setExtendErr("");
  }

  async function handleExtend() {
    if (!extendTarget || busy) return;
    const days = Number(extendDays);
    if (!Number.isFinite(days) || days < 1) {
      setExtendErr(ta("extendDaysInvalid"));
      return;
    }
    setExtendErr("");
    const actionErr = await runAction(
      extendTarget.id,
      "extend",
      { extend_days: Math.trunc(days) },
      ta("subscriptionExtendedMsg").replace("{days}", String(Math.trunc(days))),
    );
    if (actionErr) {
      setExtendErr(actionErr);
      return;
    }
    setExtendTarget(null);
    setExtendDays("30");
  }

  const subCols: ColumnDef<AdminSubscriptionRow>[] = [
    { key: "user", header: ta("userLabel"), cell: (r) => <span className="text-fg">{r.user_email || r.user_id}</span> },
    { key: "plan", header: ta("planLabel"), cell: (r) => <span className="font-medium text-fg">{r.plan_name || r.plan_id} <span className="text-fg-2 tabular-mono">v{r.plan_revision}</span></span> },
    { key: "status", header: ta("statusCol"), cell: (r) => <Badge tone={r.status === "active" ? "healthy" : "neutral"}>{adminEnumLabel(ta, r.status)}</Badge> },
    { key: "expires", header: ta("expiresLabel"), cell: (r) => (r.expires_at ? new Date(r.expires_at).toLocaleDateString() : "--") },
    { key: "windows", header: ta("windowsCol"), cell: (r) => (
      r.window_total || r.window_5h || r.window_7d ? (
        <div className="space-y-1.5">
          <WindowMini label={ta("commerceWindowTotal")} w={r.window_total} currency={currency} unit={r.quota_unit} />
          <WindowMini label={ta("commerceWindow5h")} w={r.window_5h} currency={currency} unit={r.quota_unit} />
          <WindowMini label={ta("commerceWindow7d")} w={r.window_7d} currency={currency} unit={r.quota_unit} />
        </div>
      ) : <span className="text-[12px] text-fg-2">--</span>
    ) },
    { key: "actions", header: ta("actionsCol"), align: "right", cell: (r) => (
      <div className="flex justify-end gap-1">
        <Button size="sm" variant="secondary" disabled={busy} onClick={() => { setExtendTarget(r); setExtendDays("30"); setExtendErr(""); }}>{ta("extendSubTitle")}</Button>
        <Button size="sm" variant="secondary" disabled={busy} onClick={() => void runAction(r.id, "reset-quota", {}, ta("quotaResetMsg"))}>{ta("resetQuotaBtn")}</Button>
        <Button size="sm" variant="ghost" disabled={busy} onClick={() => void runAction(r.id, "revoke", {}, ta("subscriptionRevokedMsg"))}>{ta("revokeBtn")}</Button>
      </div>
    ) },
  ];

  const orderCols: ColumnDef<AdminOrderRow>[] = [
    { key: "id", header: ta("orderIdLabel"), mono: true, cell: (r) => <span className="font-medium text-fg">{r.id}</span> },
    { key: "user", header: ta("userLabel"), cell: (r) => <span className="text-fg-2">{r.user_email || r.user_id}</span> },
    { key: "kind", header: ta("kindLabel"), cell: (r) => <Badge tone={r.kind === "plan" ? "accent" : "neutral"}>{adminEnumLabel(ta, r.kind)}</Badge> },
    { key: "plan", header: ta("planLabel"), mono: true, cell: (r) => (r.plan_id ? `${r.plan_id}${r.plan_revision ? ` v${r.plan_revision}` : ""}` : "--") },
    { key: "amount", header: ta("amountLabel"), mono: true, align: "right", cell: (r) => formatMicroAmount(r.amount_micro, r.currency || currency) },
    { key: "status", header: ta("statusCol"), cell: (r) => <Badge tone={r.status === "paid" ? "healthy" : r.status === "pending" ? "warning" : "neutral"}>{adminEnumLabel(ta, r.status)}</Badge> },
    { key: "paymux", header: ta("paymuxRefCol"), mono: true, cell: (r) => <span className="text-fg-2">{r.paymux_order_id || "--"}</span> },
    { key: "created", header: ta("createdLabel"), align: "right", cell: (r) => new Date(r.created_at).toLocaleString() },
    { key: "paid", header: ta("paidLabel"), align: "right", cell: (r) => (r.paid_at ? new Date(r.paid_at).toLocaleString() : "--") },
  ];

  const statusOptions =
    mode === "subscriptions"
      ? ["active", "scheduled", "expired", "revoked", "cancelled"]
      : ["pending", "paid", "failed", "cancelled", "expired"];

  return (
    <div className="space-y-4">
      {msg ? (
        <div
          role="status"
          aria-live="polite"
          className="rounded-md bg-positive-bg px-3 py-2 text-[14px] text-positive-fg"
        >
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div
          role="alert"
          className="rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg"
        >
          {errMsg}
        </div>
      ) : null}

      <Panel data-testid={mode === "subscriptions" ? "billing-subs-panel" : "billing-orders-panel"}>
        <PanelHeader
          title={mode === "subscriptions" ? ta("billingTabSubscriptions") : ta("billingTabOrders")}
          action={<span className="text-[12px] text-fg-2">{ta("recordsCount").replace("{count}", total.toLocaleString())}</span>}
        />
        <div className="space-y-4 p-4 md:p-5">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <Select
              id={`billing-${mode}-status`}
              label={ta("statusCol")}
              value={status}
              onChange={(value) => applyFilter(setStatus, value)}
            >
              <SelectOption value="all">{ta("logsAll")}</SelectOption>
              {statusOptions.map((s) => (
                <SelectOption key={s} value={s}>
                  {adminEnumLabel(ta, s)}
                </SelectOption>
              ))}
            </Select>
            <Input
              id={`billing-${mode}-user-id`}
              label={ta("logsUserId")}
              value={userId}
              onChange={(e) => applyFilter(setUserId, e.target.value)}
              placeholder={ta("logsUserIdPlaceholder")}
              className="tabular-mono"
            />
            {mode === "subscriptions" ? (
              <Input
                id={`billing-${mode}-plan-id`}
                label={ta("planIdLabel")}
                value={planId}
                onChange={(e) => applyFilter(setPlanId, e.target.value)}
                placeholder={ta("planIdPlaceholder")}
                className="tabular-mono"
              />
            ) : (
              <Select
                id="billing-orders-kind"
                label={ta("kindLabel")}
                value={kind}
                onChange={(value) => applyFilter(setKind, value)}
              >
                <SelectOption value="all">{ta("logsAll")}</SelectOption>
                <SelectOption value="plan">{ta("kindPlan")}</SelectOption>
                <SelectOption value="topup">{ta("kindTopup")}</SelectOption>
              </Select>
            )}
          </div>
          {mode === "subscriptions" ? (
            <DataTable
              columns={subCols}
              rows={subs}
              rowKey={(r) => r.id}
              emptyMessage={loading ? ta("loadingLabel") : ta("subsEmptyFilter")}
              framed={false}
            />
          ) : (
            <DataTable
              columns={orderCols}
              rows={orders}
              rowKey={(r) => r.id}
              emptyMessage={loading ? ta("loadingLabel") : ta("ordersEmptyFilter")}
              framed={false}
            />
          )}
        </div>
        <Pagination
          page={Math.floor(offset / PAGE_LIMIT) + 1}
          pageSize={PAGE_LIMIT}
          total={total}
          onPageChange={(p) => setOffset((p - 1) * PAGE_LIMIT)}
        />
      </Panel>

      <Modal
        open={Boolean(extendTarget)}
        onOpenChange={(open) => { if (!open) closeExtendModal(); }}
        title={ta("extendSubTitle")}
        description={extendTarget ? `${extendTarget.user_email} · ${extendTarget.plan_name}` : undefined}
        footer={
          <>
            <Button variant="ghost" disabled={busy} onClick={closeExtendModal}>{ta("cancel")}</Button>
            <Button variant="primary" loading={busy} disabled={busy} onClick={() => void handleExtend()}>{ta("extendSubTitle")}</Button>
          </>
        }
      >
        {extendErr ? (
          <div role="alert" className="mb-4 rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg">
            {extendErr}
          </div>
        ) : null}
        <Input id="extend-days-input" label={ta("extendDaysLabel")} type="number" min="1" value={extendDays} onChange={(e) => setExtendDays(e.target.value)} className="tabular-mono" disabled={busy} />
      </Modal>
    </div>
  );
}
