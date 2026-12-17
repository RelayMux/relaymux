import { Pencil, Plus } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Panel,
  PanelHeader,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { BillingRedeemPanel } from "./BillingRedeemPanel";
import { BillingSubsOrdersPanel } from "./BillingSubsOrdersPanel";
import { useAdminText } from "./i18n";
import type { AdminPlan, AdminUser } from "./types";

export function BillingOpsView() {
  const ta = useAdminText();
  const [plans, setPlans] = useState<AdminPlan[]>([]);
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [currency, setCurrency] = useState("");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [editPlan, setEditPlan] = useState<AdminPlan | null>(null);
  const [pName, setPName] = useState("");
  const [pPrice, setPPrice] = useState("29");
  const [pDays, setPDays] = useState("30");
  const [p5h, setP5h] = useState("10");
  const [p7d, setP7d] = useState("80");
  const [pScope, setPScope] = useState("*");
  const [pSort, setPSort] = useState("100");
  const [pEnabled, setPEnabled] = useState(true);
  const [grantUserId, setGrantUserId] = useState("");
  const [grantPlanId, setGrantPlanId] = useState("");

  const load = useCallback(async () => {
    const [pRes, uRes, sRes] = await Promise.all([
      apiRequest<{ data: AdminPlan[] }>("/api/v1/admin/plans"),
      apiRequest<{ data: AdminUser[] }>("/api/v1/admin/users"),
      apiRequest<{ settings: { base_currency: string } }>("/api/v1/admin/settings"),
    ]);
    const pList = pRes.data ?? [];
    const uList = uRes.data ?? [];
    setPlans(pList);
    setUsers(uList);
    setCurrency(sRes.settings?.base_currency || "");
    if (pList.length > 0) {
      setGrantPlanId((prev) => prev || pList[0].id);
    }
    if (uList.length > 0) {
      setGrantUserId((prev) => prev || uList[0].id);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  function startEditPlan(p: AdminPlan) {
    setEditPlan(p);
    setPName(p.name);
    setPPrice(String(p.price_micro / 1_000_000));
    setPDays(String(p.duration_days));
    setP5h(p.quota_5h_micro ? String(p.quota_5h_micro / 1_000_000) : "");
    setP7d(p.quota_7d_micro ? String(p.quota_7d_micro / 1_000_000) : "");
    setPScope(p.model_scope.join(","));
    setPSort(String(p.sort_order ?? 0));
    setPEnabled(p.enabled);
  }

  function resetPlanForm() {
    setEditPlan(null);
    setPName("");
    setPPrice("29");
    setPDays("30");
    setP5h("10");
    setP7d("80");
    setPScope("*");
    setPSort("100");
    setPEnabled(true);
  }

  async function handleSavePlan(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
    try {
      const scope = pScope.split(",").map((s) => s.trim()).filter(Boolean);
      const body = {
        name: pName.trim(),
        price_micro: Math.round(Number(pPrice) * 1_000_000),
        duration_days: Number(pDays),
        quota_5h_micro: p5h.trim() ? Math.round(Number(p5h) * 1_000_000) : null,
        quota_7d_micro: p7d.trim() ? Math.round(Number(p7d) * 1_000_000) : null,
        model_scope: scope.length ? scope : ["*"],
        enabled: pEnabled,
        sort_order: Number(pSort || 0),
        ...(editPlan ? { revision: editPlan.revision } : {}),
      };
      if (editPlan) {
        await apiRequest(`/api/v1/admin/plans/${editPlan.id}`, { method: "PUT", body });
        setMsg(
          ta("planPublishedMsg")
            .replace("{name}", pName.trim())
            .replace("{version}", String(editPlan.revision + 1)),
        );
      } else {
        await apiRequest("/api/v1/admin/plans", { method: "POST", body });
        setMsg(ta("planCreatedMsg"));
      }
      resetPlanForm();
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("planSaveFailed"));
    }
  }

  async function handleGrantSub() {
    if (!grantUserId || !grantPlanId) return;
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest(`/api/v1/admin/users/${grantUserId}/subscriptions`, {
        method: "POST",
        body: { plan_id: grantPlanId },
      });
      setMsg(ta("planGrantedMsg"));
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("planGrantFailed"));
    }
  }

  const planCols: ColumnDef<AdminPlan>[] = [
    {
      key: "name",
      header: ta("planLabel"),
      cell: (r) => (
        <span className="font-medium text-primary">
          {r.name} <span className="text-tertiary tabular-mono">v{r.revision}</span>
        </span>
      ),
    },
    { key: "price", header: ta("priceLabel"), mono: true, align: "right", cell: (r) => formatMicroAmount(r.price_micro, currency) },
    {
      key: "q5",
      header: ta("planLimitsCol"),
      mono: true,
      align: "right",
      cell: (r) =>
        `${r.quota_5h_micro ? formatMicroAmount(r.quota_5h_micro, currency) : "--"} / ${r.quota_7d_micro ? formatMicroAmount(r.quota_7d_micro, currency) : "--"}`,
    },
    {
      key: "status",
      header: ta("statusCol"),
      align: "right",
      cell: (r) => <Badge tone={r.enabled ? "healthy" : "neutral"}>{r.enabled ? ta("enabledLabel") : ta("disabledLabel")}</Badge>,
    },
    {
      key: "edit",
      header: "",
      align: "right",
      cell: (r) => (
        <Button size="sm" variant="ghost" aria-label={ta("ariaEditPlan").replace("{name}", r.name)} onClick={() => startEditPlan(r)}>
          <Pencil className="h-3.5 w-3.5 text-secondary" />
        </Button>
      ),
    },
  ];

  return (
    <div className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader section="billing" />
      {msg ? (
        <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[14px] text-healthy">{msg}</div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">{errMsg}</div>
      ) : null}

      <Tabs defaultValue="plans">
        <TabsList>
          <TabsTrigger value="plans">{ta("billingTabPlans")}</TabsTrigger>
          <TabsTrigger value="subscriptions">{ta("billingTabSubscriptions")}</TabsTrigger>
          <TabsTrigger value="orders">{ta("billingTabOrders")}</TabsTrigger>
          <TabsTrigger value="redeem">{ta("billingTabRedeem")}</TabsTrigger>
        </TabsList>

        <TabsContent value="plans" className="space-y-6">
          <div className="grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
            <Panel className="p-5">
              <h2 className="text-[16px] font-semibold text-primary">
                {editPlan
                  ? ta("planUpdateTitle")
                      .replace("{name}", editPlan.name)
                      .replace("{version}", String(editPlan.revision + 1))
                  : ta("planCreateTitle")}
              </h2>
              <form onSubmit={handleSavePlan} className="mt-3 grid grid-cols-2 gap-3">
                <Input label={ta("planNameLabel")} value={pName} onChange={(e) => setPName(e.target.value)} placeholder={ta("planNamePlaceholder")} required containerClassName="col-span-2" />
                <Input label={ta("priceWithCurLabel").replace("{cur}", currency || ta("currencyBase"))} value={pPrice} onChange={(e) => setPPrice(e.target.value)} className="tabular-mono" required />
                <Input label={ta("durationDaysLabel")} type="number" value={pDays} onChange={(e) => setPDays(e.target.value)} className="tabular-mono" required />
                <Input label={ta("quota5hLabel")} value={p5h} onChange={(e) => setP5h(e.target.value)} className="tabular-mono" />
                <Input label={ta("quota7dLabel")} value={p7d} onChange={(e) => setP7d(e.target.value)} className="tabular-mono" />
                <Input label={ta("modelScopeLabel")} value={pScope} onChange={(e) => setPScope(e.target.value)} placeholder={ta("modelScopePlaceholder")} className="tabular-mono" />
                <Input label={ta("sortOrder")} type="number" value={pSort} onChange={(e) => setPSort(e.target.value)} className="tabular-mono" />
                <div className="col-span-2 flex items-center justify-between gap-2">
                  <label className="flex items-center gap-2 text-[14px] text-secondary">
                    <input type="checkbox" checked={pEnabled} onChange={(e) => setPEnabled(e.target.checked)} />
                    <span>{ta("enabledLabel")}</span>
                  </label>
                  <div className="flex items-center gap-2">
                    {editPlan ? <Button type="button" size="sm" variant="ghost" onClick={resetPlanForm}>{ta("cancel")}</Button> : null}
                    <Button type="submit" variant="primary" data-testid="save-plan-btn">
                      <Plus className="h-3.5 w-3.5" />
                      <span>{editPlan ? ta("publishRevisionBtn") : ta("createPlanBtn")}</span>
                    </Button>
                  </div>
                </div>
              </form>
            </Panel>

            <Panel className="p-5">
              <h2 className="text-[16px] font-semibold text-primary">{ta("grantPlanTitle")}</h2>
              <p className="mt-1 text-[14px] leading-5 text-secondary">
                {ta("grantPlanDesc")}
              </p>
              <div className="mt-3 space-y-3">
                <div className="flex flex-col gap-1.5">
                  <label htmlFor="grant-user-select" className="text-[12px] font-medium text-secondary">{ta("userLabel")}</label>
                  <select id="grant-user-select" value={grantUserId} onChange={(e) => setGrantUserId(e.target.value)} className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary">
                    {users.map((u) => <option key={u.id} value={u.id}>{u.email}</option>)}
                  </select>
                </div>
                <div className="flex flex-col gap-1.5">
                  <label htmlFor="grant-plan-select" className="text-[12px] font-medium text-secondary">{ta("planLabel")}</label>
                  <select id="grant-plan-select" value={grantPlanId} onChange={(e) => setGrantPlanId(e.target.value)} className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary">
                    {plans.map((p) => <option key={p.id} value={p.id}>{p.name} (v{p.revision})</option>)}
                  </select>
                </div>
                <Button type="button" variant="primary" disabled={!grantUserId || !grantPlanId} onClick={() => void handleGrantSub()}>
                  {ta("grantPlanBtn")}
                </Button>
              </div>
            </Panel>
          </div>

          <Panel>
            <PanelHeader title={ta("subscriptionPlansTitle")} />
            <div className="overflow-x-auto p-4 md:p-5">
              <DataTable columns={planCols} rows={plans} rowKey={(r) => `${r.id}-${r.revision}`} emptyMessage={ta("plansEmpty")} framed={false} />
            </div>
          </Panel>
        </TabsContent>

        <TabsContent value="subscriptions">
          <BillingSubsOrdersPanel mode="subscriptions" currency={currency} />
        </TabsContent>
        <TabsContent value="orders">
          <BillingSubsOrdersPanel mode="orders" currency={currency} />
        </TabsContent>
        <TabsContent value="redeem">
          <BillingRedeemPanel plans={plans} currency={currency} />
        </TabsContent>
      </Tabs>
    </div>
  );
}
