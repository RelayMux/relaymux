import { Pencil, Plus, UserPlus } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Modal,
  Panel,
  PanelHeader,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  type ColumnDef,
} from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { BillingPlanDrawer } from "./BillingPlanDrawer";
import { BillingRedeemPanel } from "./BillingRedeemPanel";
import { BillingSubsOrdersPanel } from "./BillingSubsOrdersPanel";
import { useCommerceText } from "./commerceI18n";
import type { AdminPlan, AdminUser } from "./types";

export function BillingOpsView() {
  const ta = useCommerceText();
  const [plans, setPlans] = useState<AdminPlan[]>([]);
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [currency, setCurrency] = useState("");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [planDrawerOpen, setPlanDrawerOpen] = useState(false);
  const [editPlan, setEditPlan] = useState<AdminPlan | null>(null);
  const [grantOpen, setGrantOpen] = useState(false);
  const [grantUserId, setGrantUserId] = useState("");
  const [grantPlanId, setGrantPlanId] = useState("");
  const [granting, setGranting] = useState(false);
  const [grantErr, setGrantErr] = useState("");

  const load = useCallback(async () => {
    try {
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
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("commerceLoadFailed"));
    }
  }, [ta]);

  useEffect(() => {
    void load();
  }, [load]);

  function openCreatePlan() {
    setMsg("");
    setErrMsg("");
    setEditPlan(null);
    setPlanDrawerOpen(true);
  }

  function openEditPlan(plan: AdminPlan) {
    setMsg("");
    setErrMsg("");
    setEditPlan(plan);
    setPlanDrawerOpen(true);
  }

  function closePlanDrawer() {
    setPlanDrawerOpen(false);
    setEditPlan(null);
  }

  async function handlePlanSaved(message: string) {
    setMsg(message);
    setErrMsg("");
    setPlanDrawerOpen(false);
    setEditPlan(null);
    await load();
  }

  function openGrant() {
    setMsg("");
    setErrMsg("");
    setGrantErr("");
    setGrantUserId(users[0]?.id ?? "");
    setGrantPlanId(plans[0]?.id ?? "");
    setGrantOpen(true);
  }

  function closeGrant() {
    if (granting) return;
    setGrantOpen(false);
    setGrantErr("");
  }

  async function handleGrantSub(e: FormEvent) {
    e.preventDefault();
    if (!grantUserId || !grantPlanId || granting) return;
    setErrMsg("");
    setMsg("");
    setGrantErr("");
    setGranting(true);
    try {
      await apiRequest(`/api/v1/admin/users/${grantUserId}/subscriptions`, {
        method: "POST",
        body: { plan_id: grantPlanId },
      });
      setMsg(ta("planGrantedMsg"));
      setGrantOpen(false);
      setGrantUserId(users[0]?.id ?? "");
      setGrantPlanId(plans[0]?.id ?? "");
      await load();
    } catch (err) {
      setGrantErr(err instanceof ApiError ? err.message : ta("planGrantFailed"));
    } finally {
      setGranting(false);
    }
  }

  const planCols: ColumnDef<AdminPlan>[] = [
    {
      key: "name",
      header: ta("planLabel"),
      sortable: true,
      sortValue: (r) => r.name,
      cell: (r) => (
        <span className="font-medium text-arco-text-1">
          {r.name} <span className="text-arco-text-3 tabular-mono">v{r.revision}</span>
        </span>
      ),
    },
    {
      key: "price",
      header: ta("priceLabel"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.price_micro,
      cell: (r) => formatMicroAmount(r.price_micro, currency),
    },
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
      sortable: true,
      sortValue: (r) => (r.enabled ? 1 : 0),
      cell: (r) => (
        <Badge tone={r.enabled ? "healthy" : "neutral"}>
          {r.enabled ? ta("enabledLabel") : ta("disabledLabel")}
        </Badge>
      ),
    },
    {
      key: "edit",
      header: "",
      align: "right",
      hideable: false,
      cell: (r) => (
        <Button
          size="sm"
          variant="ghost"
          aria-label={ta("ariaEditPlan").replace("{name}", r.name)}
          onClick={() => openEditPlan(r)}
        >
          <Pencil className="h-3.5 w-3.5 text-arco-text-2" />
        </Button>
      ),
    },
  ];

  return (
    <div className="mx-auto w-full max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader section="billing" />
      {msg ? (
        <div
          role="status"
          aria-live="polite"
          className="rounded-arco-medium bg-arco-success-light-1 px-3 py-2 text-[14px] text-arco-success-6"
        >
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div
          role="alert"
          className="rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6"
        >
          {errMsg}
        </div>
      ) : null}

      <Tabs defaultValue="plans">
        <TabsList>
          <TabsTrigger value="plans">{ta("billingTabPlans")}</TabsTrigger>
          <TabsTrigger value="subscriptions">{ta("billingTabSubscriptions")}</TabsTrigger>
          <TabsTrigger value="orders">{ta("billingTabOrders")}</TabsTrigger>
          <TabsTrigger value="redeem">{ta("billingTabRedeem")}</TabsTrigger>
        </TabsList>

        <TabsContent value="plans" className="space-y-6">
          <Panel>
            <PanelHeader
              title={ta("subscriptionPlansTitle")}
              action={
                <>
                  <Button
                    size="sm"
                    variant="secondary"
                    disabled={users.length === 0 || plans.length === 0}
                    onClick={openGrant}
                  >
                    <UserPlus className="h-3.5 w-3.5" />
                    <span>{ta("grantPlanBtn")}</span>
                  </Button>
                  <Button
                    size="sm"
                    variant="primary"
                    onClick={openCreatePlan}
                    data-testid="create-plan"
                  >
                    <Plus className="h-3.5 w-3.5" />
                    <span>{ta("commerceNewPlanBtn")}</span>
                  </Button>
                </>
              }
            />
            <div className="p-4 md:p-5">
              <DataTable
                columns={planCols}
                rows={plans}
                rowKey={(r) => `${r.id}-${r.revision}`}
                emptyMessage={ta("plansEmpty")}
                framed={false}
                enableColumnToggle
                pageSizeOptions={[20, 50, 100]}
              />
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

      <BillingPlanDrawer
        open={planDrawerOpen}
        plan={editPlan}
        currency={currency}
        onClose={closePlanDrawer}
        onSaved={handlePlanSaved}
      />

      <Modal
        open={grantOpen}
        onOpenChange={(open) => {
          if (!open) closeGrant();
        }}
        title={ta("grantPlanTitle")}
        description={ta("grantPlanDesc")}
        footer={
          <>
            <Button variant="ghost" disabled={granting} onClick={closeGrant}>
              {ta("cancel")}
            </Button>
            <Button
              type="submit"
              form="grant-plan-form"
              variant="primary"
              loading={granting}
              disabled={!grantUserId || !grantPlanId}
            >
              {ta("grantPlanBtn")}
            </Button>
          </>
        }
      >
        {grantErr ? (
          <div
            role="alert"
            className="mb-4 rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6"
          >
            {grantErr}
          </div>
        ) : null}
        <form id="grant-plan-form" onSubmit={handleGrantSub} className="space-y-4">
          <Select
            id="grant-user-select"
            label={ta("userLabel")}
            value={grantUserId}
            onChange={setGrantUserId}
            disabled={granting}
          >
            {users.map((u) => (
              <SelectOption key={u.id} value={u.id}>
                {u.email}
              </SelectOption>
            ))}
          </Select>
          <Select
            id="grant-plan-select"
            label={ta("planLabel")}
            value={grantPlanId}
            onChange={setGrantPlanId}
            disabled={granting}
          >
            {plans.map((p) => (
              <SelectOption key={p.id} value={p.id}>
                {p.name} (v{p.revision})
              </SelectOption>
            ))}
          </Select>
        </form>
      </Modal>
    </div>
  );
}
