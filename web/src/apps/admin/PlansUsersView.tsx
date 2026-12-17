import { Ban, Pencil, Plus, Ticket, UserPlus } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  CodeBlock,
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
import { useAdminText } from "./i18n";
import { TiersKeysPanel } from "./TiersKeysPanel";
import type {
  AdminAccessTier,
  AdminApiKey,
  AdminPlan,
  AdminRedeemBatch,
  AdminUser,
} from "./types";

export function PlansUsersView() {
  const ta = useAdminText();
  const [plans, setPlans] = useState<AdminPlan[]>([]);
  const [batches, setBatches] = useState<AdminRedeemBatch[]>([]);
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [tiers, setTiers] = useState<AdminAccessTier[]>([]);
  const [keys, setKeys] = useState<AdminApiKey[]>([]);
  const [currency, setCurrency] = useState("");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  // Plan create / edit (immutable revision + 1)
  const [editPlan, setEditPlan] = useState<AdminPlan | null>(null);
  const [pName, setPName] = useState("");
  const [pPrice, setPPrice] = useState("29");
  const [pDays, setPDays] = useState("30");
  const [p5h, setP5h] = useState("10");
  const [p7d, setP7d] = useState("80");
  const [pScope, setPScope] = useState("*");
  const [pSort, setPSort] = useState("100");
  const [pEnabled, setPEnabled] = useState(true);

  // Redeem batch
  const [bKind, setBKind] = useState<"wallet" | "plan">("wallet");
  const [bAmount, setBAmount] = useState("10");
  const [bPlanId, setBPlanId] = useState("");
  const [bCount, setBCount] = useState("5");
  const [bExpires, setBExpires] = useState("");
  const [mintedCsv, setMintedCsv] = useState("");

  // User create + adjust + grant
  const [newEmail, setNewEmail] = useState("");
  const [newPass, setNewPass] = useState("");
  const [newRole, setNewRole] = useState<"user" | "admin">("user");
  const [newBal, setNewBal] = useState("0");
  const [targetUserId, setTargetUserId] = useState("");
  const [adjustDelta, setAdjustDelta] = useState("10");
  const [grantPlanId, setGrantPlanId] = useState("");

  const load = useCallback(async () => {
    const [pRes, bRes, uRes, tRes, kRes, sRes] = await Promise.all([
      apiRequest<{ data: AdminPlan[] }>("/api/v1/admin/plans"),
      apiRequest<{ data: AdminRedeemBatch[] }>("/api/v1/admin/redeem-batches"),
      apiRequest<{ data: AdminUser[] }>("/api/v1/admin/users"),
      apiRequest<{ data: AdminAccessTier[] }>("/api/v1/admin/tiers"),
      apiRequest<{ data: AdminApiKey[] }>("/api/v1/admin/keys"),
      apiRequest<{ settings: { base_currency: string } }>("/api/v1/admin/settings"),
    ]);
    const pList = pRes.data ?? [];
    const uList = uRes.data ?? [];
    setPlans(pList);
    setBatches(bRes.data ?? []);
    setUsers(uList);
    setTiers(tRes.data ?? []);
    setKeys(kRes.data ?? []);
    setCurrency(sRes.settings?.base_currency || "");
    if (pList.length > 0) {
      if (!bPlanId) setBPlanId(pList[0].id);
      if (!grantPlanId) setGrantPlanId(pList[0].id);
    }
    if (uList.length > 0 && !targetUserId) {
      setTargetUserId(uList[0].id);
    }
  }, [bPlanId, grantPlanId, targetUserId]);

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
        setMsg(`Published plan ${pName.trim()} v${editPlan.revision + 1}.`);
      } else {
        await apiRequest("/api/v1/admin/plans", { method: "POST", body });
        setMsg("Subscription plan created.");
      }
      resetPlanForm();
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to save plan");
    }
  }

  async function handleCreateBatch(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
    try {
      const expiresDate = new Date(bExpires);
      const codeExpiresAt =
        bExpires.trim() !== "" && !Number.isNaN(expiresDate.getTime())
          ? expiresDate.toISOString()
          : undefined;
      const common = {
        code_count: Number(bCount),
        ...(codeExpiresAt ? { code_expires_at: codeExpiresAt } : {}),
      };
      const res = await apiRequest<{ csv: string; codes: string[] }>("/api/v1/admin/redeem-batches", {
        method: "POST",
        body:
          bKind === "wallet"
            ? { kind: "wallet", amount_micro: Math.round(Number(bAmount) * 1_000_000), ...common }
            : { kind: "plan", plan_id: bPlanId, ...common },
      });
      setBExpires("");
      setMintedCsv(res.csv);
      setMsg(`Generated ${res.codes.length} redemption code(s). Copy the CSV below now — plaintext is shown once.`);
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to create redeem batch");
    }
  }

  async function handleRevokeBatch(id: string) {
    setErrMsg("");
    try {
      await apiRequest(`/api/v1/admin/redeem-batches/${id}/revoke`, { method: "POST" });
      setMsg(`Revoked unused codes in batch ${id}.`);
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to revoke batch");
    }
  }

  async function handleCreateUser(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest("/api/v1/admin/users", {
        method: "POST",
        body: {
          email: newEmail.trim(),
          password: newPass,
          role: newRole,
          balance_micro: Math.round(Number(newBal || 0) * 1_000_000),
        },
      });
      setNewEmail("");
      setNewPass("");
      setNewBal("0");
      setMsg("Account created.");
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to create user");
    }
  }

  async function handleAdjustUser(e: FormEvent) {
    e.preventDefault();
    if (!targetUserId) return;
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest(`/api/v1/admin/users/${targetUserId}/adjust`, {
        method: "POST",
        body: { delta_micro: Math.round(Number(adjustDelta) * 1_000_000), note: "admin console adjustment" },
      });
      setMsg("User balance adjusted.");
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to adjust balance");
    }
  }

  async function handleGrantSub() {
    if (!targetUserId || !grantPlanId) return;
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest(`/api/v1/admin/users/${targetUserId}/subscriptions`, {
        method: "POST",
        body: { plan_id: grantPlanId },
      });
      setMsg("Subscription plan granted to user.");
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to grant subscription");
    }
  }

  const planCols: ColumnDef<AdminPlan>[] = [
    { key: "name", header: "Plan", cell: (r) => <span className="font-medium text-primary">{r.name}</span> },
    { key: "rev", header: "Rev", mono: true, cell: (r) => `v${r.revision}` },
    { key: "price", header: "Price", mono: true, align: "right", cell: (r) => formatMicroAmount(r.price_micro, currency) },
    { key: "q5", header: "5h Limit", mono: true, align: "right", cell: (r) => (r.quota_5h_micro ? formatMicroAmount(r.quota_5h_micro, currency) : "--") },
    { key: "q7", header: "7d Limit", mono: true, align: "right", cell: (r) => (r.quota_7d_micro ? formatMicroAmount(r.quota_7d_micro, currency) : "--") },
    { key: "status", header: "Status", align: "right", cell: (r) => <Badge tone={r.enabled ? "healthy" : "neutral"}>{r.enabled ? "Enabled" : "Disabled"}</Badge> },
    {
      key: "edit",
      header: "",
      align: "right",
      cell: (r) => (
        <Button size="sm" variant="ghost" aria-label={`Edit plan ${r.name}`} onClick={() => startEditPlan(r)}>
          <Pencil className="h-3.5 w-3.5 text-secondary" />
        </Button>
      ),
    },
  ];

  const batchCols: ColumnDef<AdminRedeemBatch>[] = [
    { key: "id", header: "Batch ID", mono: true, cell: (r) => r.id },
    { key: "kind", header: "Kind", cell: (r) => <Badge>{r.kind}</Badge> },
    {
      key: "value",
      header: "Value / Plan",
      mono: true,
      cell: (r) => (r.kind === "wallet" && r.amount_micro ? formatMicroAmount(r.amount_micro, currency) : `${r.plan_id ?? ""} v${r.plan_revision ?? ""}`),
    },
    { key: "counts", header: "Used / Revoked / Total", mono: true, align: "right", cell: (r) => `${r.redeemed_count} / ${r.revoked_count} / ${r.code_count}` },
    {
      key: "act",
      header: "",
      align: "right",
      cell: (r) => (
        <Button size="sm" variant="ghost" onClick={() => void handleRevokeBatch(r.id)}>
          <Ban className="h-3.5 w-3.5 text-danger" />
        </Button>
      ),
    },
  ];

  const userCols: ColumnDef<AdminUser>[] = [
    { key: "email", header: "Email", mono: true, cell: (r) => <span className="font-medium text-primary">{r.email}</span> },
    { key: "role", header: "Role", cell: (r) => <Badge tone={r.role === "admin" ? "accent" : "neutral"}>{r.role}</Badge> },
    { key: "bal", header: "Balance", mono: true, align: "right", cell: (r) => formatMicroAmount(r.balance_micro, currency) },
    { key: "held", header: "Held", mono: true, align: "right", cell: (r) => formatMicroAmount(r.held_micro, currency) },
    { key: "totp", header: "2FA", align: "right", cell: (r) => <Badge tone={r.totp_enabled ? "healthy" : "neutral"}>{r.totp_enabled ? "On" : "Off"}</Badge> },
  ];

  return (
    <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
      {msg ? <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy">{msg}</div> : null}
      {errMsg ? <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">{errMsg}</div> : null}

      <Tabs defaultValue="plans">
        <TabsList>
          <TabsTrigger value="plans">Plans & Redeem</TabsTrigger>
          <TabsTrigger value="users">Users & Grants</TabsTrigger>
          <TabsTrigger value="tiers">Access Tiers & Keys</TabsTrigger>
        </TabsList>

        <TabsContent value="plans" className="space-y-5">
          <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
            <Panel className="p-5">
              <h2 className="text-[14px] font-medium text-primary">
                {editPlan ? `Update Plan · ${editPlan.name} (Publishes v${editPlan.revision + 1})` : "Create Subscription Plan"}
              </h2>
              <form onSubmit={handleSavePlan} className="mt-3 grid grid-cols-2 gap-3">
                <Input label="Plan Name" value={pName} onChange={(e) => setPName(e.target.value)} placeholder="Pro Monthly" required containerClassName="col-span-2" />
                <Input label={`Price (${currency || "Base"})`} value={pPrice} onChange={(e) => setPPrice(e.target.value)} className="tabular-mono" required />
                <Input label="Duration (Days)" type="number" value={pDays} onChange={(e) => setPDays(e.target.value)} className="tabular-mono" required />
                <Input label="5h Quota" value={p5h} onChange={(e) => setP5h(e.target.value)} className="tabular-mono" />
                <Input label="7d Quota" value={p7d} onChange={(e) => setP7d(e.target.value)} className="tabular-mono" />
                <Input label="Model Scope" value={pScope} onChange={(e) => setPScope(e.target.value)} placeholder="* or model-a,model-b" className="tabular-mono" />
                <Input label={ta("sortOrder")} type="number" value={pSort} onChange={(e) => setPSort(e.target.value)} className="tabular-mono" />
                <div className="col-span-2 flex items-center justify-between gap-2">
                  <label className="flex items-center gap-2 text-[12px] text-secondary">
                    <input type="checkbox" checked={pEnabled} onChange={(e) => setPEnabled(e.target.checked)} />
                    <span>Enabled</span>
                  </label>
                  <div className="flex items-center gap-2">
                    {editPlan ? <Button type="button" size="sm" variant="ghost" onClick={resetPlanForm}>Cancel</Button> : null}
                    <Button type="submit" variant="primary" data-testid="save-plan-btn">
                      <Plus className="h-3.5 w-3.5" />
                      <span>{editPlan ? "Publish New Revision" : "Create Plan"}</span>
                    </Button>
                  </div>
                </div>
              </form>
            </Panel>

            <Panel className="p-5">
              <div className="flex items-center gap-2">
                <Ticket className="h-4 w-4 text-accent" />
                <h2 className="text-[14px] font-medium text-primary">Mint Redemption Code Batch</h2>
              </div>
              <form onSubmit={handleCreateBatch} className="mt-3 grid grid-cols-2 gap-3">
                <div className="flex flex-col gap-1.5">
                  <label className="text-[12px] font-medium text-secondary">Kind</label>
                  <select value={bKind} onChange={(e) => setBKind(e.target.value as "wallet" | "plan")} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
                    <option value="wallet">Wallet Credits</option>
                    <option value="plan">Subscription Plan</option>
                  </select>
                </div>
                <Input label="Code Count" type="number" min="1" max="1000" value={bCount} onChange={(e) => setBCount(e.target.value)} className="tabular-mono" required />
                <Input label={ta("codeExpiresAt")} type="datetime-local" value={bExpires} onChange={(e) => setBExpires(e.target.value)} className="tabular-mono" containerClassName="col-span-2" />
                {bKind === "wallet" ? (
                  <Input label={`Amount (${currency || "Base"})`} value={bAmount} onChange={(e) => setBAmount(e.target.value)} className="tabular-mono" containerClassName="col-span-2" required />
                ) : (
                  <div className="col-span-2 flex flex-col gap-1.5">
                    <label className="text-[12px] font-medium text-secondary">Target Plan</label>
                    <select value={bPlanId} onChange={(e) => setBPlanId(e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
                      {plans.map((p) => <option key={p.id} value={p.id}>{p.name} (v{p.revision})</option>)}
                    </select>
                  </div>
                )}
                <div className="col-span-2 flex justify-end">
                  <Button type="submit" variant="primary">Generate Codes</Button>
                </div>
              </form>
              {mintedCsv ? <div className="mt-3"><CodeBlock code={mintedCsv} copyLabel="Copy CSV" copiedLabel="Copied" /></div> : null}
            </Panel>
          </div>

          <Panel>
            <PanelHeader title="Subscription Plans" />
            <div className="p-3">
              <DataTable columns={planCols} rows={plans} rowKey={(r) => `${r.id}-${r.revision}`} emptyMessage="No subscription plans yet." className="border-0" />
            </div>
          </Panel>

          <Panel>
            <PanelHeader title="Redemption Batches" />
            <div className="p-3">
              <DataTable columns={batchCols} rows={batches} rowKey={(r) => r.id} emptyMessage="No redemption batches minted yet." className="border-0" />
            </div>
          </Panel>
        </TabsContent>

        <TabsContent value="users" className="space-y-5">
          <Panel className="p-5">
            <div className="flex items-center gap-2">
              <UserPlus className="h-4 w-4 text-accent" />
              <h2 className="text-[14px] font-medium text-primary">Create Account</h2>
            </div>
            <form onSubmit={handleCreateUser} className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-4">
              <Input label="Email" type="email" value={newEmail} onChange={(e) => setNewEmail(e.target.value)} placeholder="dev@company.com" required />
              <Input label="Password" type="password" value={newPass} onChange={(e) => setNewPass(e.target.value)} placeholder="Min 8 chars" required />
              <div className="flex flex-col gap-1.5">
                <label className="text-[12px] font-medium text-secondary">Role</label>
                <select value={newRole} onChange={(e) => setNewRole(e.target.value as "user" | "admin")} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
                  <option value="user">user</option>
                  <option value="admin">admin</option>
                </select>
              </div>
              <Input label={`Initial Balance (${currency || "Base"})`} type="number" step="0.01" min="0" value={newBal} onChange={(e) => setNewBal(e.target.value)} className="tabular-mono" />
              <div className="md:col-span-4 flex justify-end">
                <Button type="submit" variant="primary" size="sm">Create Account</Button>
              </div>
            </form>
          </Panel>

          <Panel>
            <PanelHeader title="Users · Balance & Subscription Grant" />
            <div className="space-y-4 p-4">
              <form onSubmit={handleAdjustUser} className="flex flex-wrap items-end gap-3">
                <div className="flex min-w-[200px] flex-1 flex-col gap-1.5">
                  <label className="text-[12px] font-medium text-secondary">Target User</label>
                  <select value={targetUserId} onChange={(e) => setTargetUserId(e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
                    {users.map((u) => <option key={u.id} value={u.id}>{u.email}</option>)}
                  </select>
                </div>
                <Input label={`Delta (${currency || "Base"})`} value={adjustDelta} onChange={(e) => setAdjustDelta(e.target.value)} className="w-28 tabular-mono" />
                <Button type="submit" variant="secondary">Adjust Wallet</Button>
                {plans.length > 0 ? (
                  <>
                    <select value={grantPlanId} onChange={(e) => setGrantPlanId(e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
                      {plans.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                    </select>
                    <Button type="button" variant="primary" onClick={() => void handleGrantSub()}>Grant Plan</Button>
                  </>
                ) : null}
              </form>
              <DataTable columns={userCols} rows={users} rowKey={(r) => r.id} className="border-0" />
            </div>
          </Panel>
        </TabsContent>

        <TabsContent value="tiers">
          <TiersKeysPanel tiers={tiers} users={users} keys={keys} currency={currency} onReload={load} />
        </TabsContent>
      </Tabs>
    </div>
  );
}
