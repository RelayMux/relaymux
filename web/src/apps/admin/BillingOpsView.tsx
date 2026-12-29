import { Pencil, Plus, UserPlus } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Modal,
  Panel,
  PanelHeader,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  type ColumnDef,
} from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { useI18n } from "@/i18n";
import { ApiError, apiRequest } from "@/lib/api";
import { useReferenceMoney } from "@/lib/display-currency-context";
import { formatPlanLimitsSummary, normalizeQuotaUnit, normalizeStackingMode } from "@/lib/quota";
import { AdminPageHeader } from "./AdminPageHeader";
import { BillingPlanDrawer } from "./BillingPlanDrawer";
import { BillingRedeemPanel } from "./BillingRedeemPanel";
import { BillingSubsOrdersPanel } from "./BillingSubsOrdersPanel";
import { useCommerceText } from "./commerceI18n";
import type { AdminPlan, AdminSettingsPayload, AdminUser } from "./types";

export function BillingOpsView() {
  const ta = useCommerceText();
  const { locale } = useI18n();
  const referenceMoney = useReferenceMoney();
  const [plans, setPlans] = useState<AdminPlan[]>([]);
  const [plansEnabled, setPlansEnabled] = useState(true);
  const [defaultTab, setDefaultTab] = useState<"plans" | "redeem" | null>(null);
  const [selectedTab, setSelectedTab] = useState<string | null>(null);
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [currency, setCurrency] = useState("");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [planDrawerOpen, setPlanDrawerOpen] = useState(false);
  const [editPlan, setEditPlan] = useState<AdminPlan | null>(null);
  const [grantOpen, setGrantOpen] = useState(false);
  const [grantUserId, setGrantUserId] = useState("");
  const [grantPlanId, setGrantPlanId] = useState("");
  const [grantQueue, setGrantQueue] = useState(false);
  const [grantSourceRef, setGrantSourceRef] = useState("");
  const [granting, setGranting] = useState(false);
  const [grantErr, setGrantErr] = useState("");

  const load = useCallback(async () => {
    try {
      const [pRes, uRes, sRes] = await Promise.all([
        apiRequest<{ data: AdminPlan[] }>("/api/v1/admin/plans"),
        apiRequest<{ data: AdminUser[] }>("/api/v1/admin/users"),
        apiRequest<AdminSettingsPayload>("/api/v1/admin/settings"),
      ]);
      const pList = pRes.data ?? [];
      const uList = uRes.data ?? [];
      setPlans(pList);
      const nextPlansEnabled = sRes.console_config?.portal_modules?.plans ?? true;
      setPlansEnabled(nextPlansEnabled);
      setDefaultTab((current) => current ?? (!nextPlansEnabled && !sRes.paymux?.enabled ? "redeem" : "plans"));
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
    setGrantQueue(false);
    setGrantSourceRef("");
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
        body: {
          plan_id: grantPlanId,
          ...(grantQueue ? { queue: true } : {}),
          ...(grantSourceRef.trim() ? { source_ref: grantSourceRef.trim() } : {}),
        },
      });
      setMsg(ta("planGrantedMsg"));
      setGrantOpen(false);
      setGrantUserId(users[0]?.id ?? "");
      setGrantPlanId(plans[0]?.id ?? "");
      setGrantQueue(false);
      setGrantSourceRef("");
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
        <span className="font-medium text-fg">
          {r.name} <span className="text-fg-2 tabular-mono">v{r.revision}</span>
        </span>
      ),
    },
    {
      key: "unit",
      header: ta("planUnitCol"),
      cell: (r) => {
        const unit = normalizeQuotaUnit(r.quota_unit);
        const stacking = normalizeStackingMode(r.stacking_mode);
        const unitText =
          unit === "tokens"
            ? ta("planUnitTokens")
            : unit === "requests"
              ? ta("planUnitRequests")
              : ta("planUnitMoney").replace("{cur}", currency || ta("currencyBase"));
        return (
          <div className="flex flex-wrap gap-1.5">
            <Badge tone={unit === "money" ? "neutral" : "accent"}>{unitText}</Badge>
            <Badge tone={stacking === "parallel" ? "healthy" : "neutral"}>
              {stacking === "parallel" ? ta("planStackingParallelShort") : ta("planStackingQueueShort")}
            </Badge>
          </div>
        );
      },
    },
    {
      key: "price",
      header: ta("priceLabel"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.price_micro,
      cell: (r) => referenceMoney(r.price_micro, currency),
    },
    {
      key: "q5",
      header: ta("planLimitsCol"),
      mono: true,
      align: "right",
      cell: (r) =>
        formatPlanLimitsSummary(r, currency, referenceMoney, locale, {
          total: ta("commerceWindowTotal"),
          h5: ta("commerceWindow5h"),
          d7: ta("commerceWindow7d"),
        }),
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
          <Pencil className="h-3.5 w-3.5 text-fg-2" />
        </Button>
      ),
    },
  ];

  return (
    <div className="w-full min-w-0 space-y-6 px-6 pt-3 pb-6">
      <AdminPageHeader section="billing" />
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

      <Tabs value={selectedTab ?? defaultTab ?? "plans"} onValueChange={setSelectedTab}>
        <TabsList>
          <TabsTrigger value="plans">{ta("billingTabPlans")}</TabsTrigger>
          <TabsTrigger value="subscriptions">{ta("billingTabSubscriptions")}</TabsTrigger>
          <TabsTrigger value="orders">{ta("billingTabOrders")}</TabsTrigger>
          <TabsTrigger value="redeem">{ta("billingTabRedeem")}</TabsTrigger>
        </TabsList>

        <TabsContent value="plans" className="space-y-4">
          {!plansEnabled ? (
            <div role="status" className="rounded-md bg-warning-bg px-3 py-2 text-[14px] text-warning-fg">
              {ta("commercePlansDisabled")}
            </div>
          ) : null}
          <Panel>
            <PanelHeader
              title={
                <div className="flex flex-wrap items-center gap-2">
                  <span>{ta("subscriptionPlansTitle")}</span>
                  {currency ? (
                    <Badge tone="neutral" data-testid="plans-ledger-currency">
                      {ta("planLedgerCurrencyBadge").replace("{cur}", currency)}
                    </Badge>
                  ) : null}
                </div>
              }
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
            className="mb-4 rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg"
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
          <Input
            id="grant-source-ref"
            label={ta("grantSourceRefLabel")}
            value={grantSourceRef}
            onChange={(e) => setGrantSourceRef(e.target.value)}
            placeholder={ta("grantSourceRefPlaceholder")}
            className="tabular-mono"
            disabled={granting}
          />
          <Checkbox checked={grantQueue} onChange={(e) => setGrantQueue(e.target.checked)} disabled={granting}>
            {ta("grantQueueLabel")}
          </Checkbox>
        </form>
      </Modal>
    </div>
  );
}
