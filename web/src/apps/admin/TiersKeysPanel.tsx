import { KeyRound, Plus, ShieldCheck, Trash2 } from "lucide-react";
import { type FormEvent, useState } from "react";
import {
  Badge,
  Button,
  CodeBlock,
  DataTable,
  Input,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { useAdminText } from "./i18n";
import type { AdminAccessTier, AdminApiKey, AdminUser } from "./types";

function parseNullableInt(raw: string): number | null {
  const value = raw.trim();
  if (value === "") return null;
  const n = Number(value);
  return Number.isFinite(n) ? Math.trunc(n) : null;
}

export function TiersKeysPanel({
  tiers,
  users,
  keys,
  currency,
  onReload,
}: {
  tiers: AdminAccessTier[];
  users: AdminUser[];
  keys: AdminApiKey[];
  currency: string;
  onReload: () => Promise<void>;
}) {
  const ta = useAdminText();
  // Tier form
  const [editTierId, setEditTierId] = useState<string | null>(null);
  const [tSlug, setTSlug] = useState("");
  const [tName, setTName] = useState("");
  const [tModels, setTModels] = useState("*");
  const [tRpm, setTRpm] = useState("120");
  const [tConc, setTConc] = useState("10");
  const [tAsync, setTAsync] = useState("5");
  const [tDefault, setTDefault] = useState(false);
  const [tSort, setTSort] = useState("0");

  // User tier override
  const [ovUserId, setOvUserId] = useState(users[0]?.id ?? "");
  const [ovTierId, setOvTierId] = useState(tiers[0]?.id ?? "");
  const [ovRpm, setOvRpm] = useState("");
  const [ovConc, setOvConc] = useState("");
  const [ovAsync, setOvAsync] = useState("");
  const [ovBypass, setOvBypass] = useState(false);

  // Admin key issuance
  const [keyUserId, setKeyUserId] = useState(users[0]?.id ?? "");
  const [keyName, setKeyName] = useState("");
  const [keyModels, setKeyModels] = useState("*");
  const [keyBudget, setKeyBudget] = useState("");
  const [mintedSecret, setMintedSecret] = useState("");

  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  function startEditTier(t: AdminAccessTier) {
    setEditTierId(t.id);
    setTSlug(t.slug);
    setTName(t.name);
    setTModels(t.allowed_models.join(","));
    setTRpm(String(t.rpm_limit));
    setTConc(String(t.max_concurrency));
    setTAsync(String(t.max_async_tasks));
    setTDefault(Boolean(t.is_default));
    setTSort(String(t.sort_order));
  }

  async function handleSaveTier(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
    try {
      const allowed = tModels.split(",").map((s) => s.trim()).filter(Boolean);
      const body = {
        slug: tSlug.trim(),
        name: tName.trim(),
        allowed_models: allowed.length ? allowed : ["*"],
        rpm_limit: Number(tRpm || 60),
        max_concurrency: Number(tConc || 5),
        max_async_tasks: Number(tAsync || 0),
        is_default: tDefault,
        sort_order: Number(tSort || 0),
      };
      if (editTierId) {
        await apiRequest(`/api/v1/admin/tiers/${editTierId}`, { method: "PUT", body });
        setMsg(`Updated access tier ${tName.trim()}.`);
      } else {
        await apiRequest("/api/v1/admin/tiers", { method: "POST", body });
        setMsg(`Created access tier ${tName.trim()}.`);
      }
      setEditTierId(null);
      setTSlug("");
      setTName("");
      await onReload();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to save access tier");
    }
  }

  async function handleAssignTier(e: FormEvent) {
    e.preventDefault();
    const uid = ovUserId || users[0]?.id;
    const tid = ovTierId || tiers[0]?.id;
    if (!uid || !tid) return;
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest(`/api/v1/admin/users/${uid}/tier`, {
        method: "PUT",
        body: {
          tier_id: tid,
          rpm_limit_override: parseNullableInt(ovRpm),
          max_concurrency_override: parseNullableInt(ovConc),
          max_async_tasks_override: parseNullableInt(ovAsync),
          bypass_rate_limits: ovBypass,
        },
      });
      setMsg("Assigned access tier override to user.");
      await onReload();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to assign tier");
    }
  }

  async function handleCreateAdminKey(e: FormEvent) {
    e.preventDefault();
    const uid = keyUserId || users[0]?.id;
    if (!uid) return;
    setErrMsg("");
    setMsg("");
    try {
      const allowed = keyModels.split(",").map((s) => s.trim()).filter(Boolean);
      const budgetMicro = keyBudget.trim() ? Math.round(Number(keyBudget) * 1_000_000) : null;
      const res = await apiRequest<{ secret: string }>("/api/v1/admin/keys", {
        method: "POST",
        body: {
          user_id: uid,
          name: keyName.trim() || "admin-issued",
          allowed_models: allowed.length ? allowed : ["*"],
          budget_micro: budgetMicro,
        },
      });
      setMintedSecret(res.secret);
      setKeyName("");
      setKeyBudget("");
      setMsg("Virtual API key issued (copy secret once).");
      await onReload();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to issue API key");
    }
  }

  async function handleRevokeKey(id: string) {
    setErrMsg("");
    try {
      await apiRequest(`/api/v1/admin/keys/${id}`, { method: "DELETE" });
      await onReload();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to revoke key");
    }
  }

  const tierCols: ColumnDef<AdminAccessTier>[] = [
    {
      key: "name",
      header: "Access Tier",
      cell: (r) => (
        <span className="font-medium text-primary">
          {r.name} ({r.slug}){r.is_default ? " · default" : ""}
        </span>
      ),
    },
    { key: "models", header: "Allowed Models", mono: true, cell: (r) => <span className="text-[12px] text-secondary">{r.allowed_models.join(", ")}</span> },
    { key: "rpm", header: "RPM / Conc / Async", mono: true, align: "right", cell: (r) => `${r.rpm_limit} / ${r.max_concurrency} / ${r.max_async_tasks} · #${r.sort_order}` },
    {
      key: "edit",
      header: "",
      align: "right",
      cell: (r) => <Button size="sm" variant="ghost" onClick={() => startEditTier(r)}>Edit</Button>,
    },
  ];

  const keyCols: ColumnDef<AdminApiKey>[] = [
    { key: "name", header: "Name", mono: true, cell: (r) => <span className="font-medium text-primary">{r.name || "Untitled"}</span> },
    { key: "user", header: "User ID", mono: true, cell: (r) => <span className="text-[12px] text-secondary">{r.user_id}</span> },
    { key: "prefix", header: "Prefix", mono: true, cell: (r) => `${r.key_prefix}...` },
    {
      key: "budget",
      header: "Spent / Cap",
      mono: true,
      align: "right",
      cell: (r) =>
        r.budget_micro !== null
          ? `${formatMicroAmount(r.spent_micro, currency)} / ${formatMicroAmount(r.budget_micro, currency)}`
          : `${formatMicroAmount(r.spent_micro, currency)} / Unlimited`,
    },
    { key: "status", header: "Status", align: "right", cell: (r) => <Badge tone={r.status === "active" ? "healthy" : "neutral"}>{r.status}</Badge> },
    {
      key: "act",
      header: "",
      align: "right",
      cell: (r) =>
        r.status === "active" ? (
          <Button size="sm" variant="ghost" onClick={() => void handleRevokeKey(r.id)}>
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        ) : null,
    },
  ];

  return (
    <div className="space-y-5">
      {msg ? <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy">{msg}</div> : null}
      {errMsg ? <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">{errMsg}</div> : null}

      <Panel>
        <PanelHeader title="Access Tiers (Model Eligibility — Physically Separate from Subscriptions)" />
        <div className="space-y-4 p-4">
          <form onSubmit={handleSaveTier} className="grid grid-cols-1 gap-3 md:grid-cols-4">
            <Input label="Slug" value={tSlug} onChange={(e) => setTSlug(e.target.value)} placeholder="enterprise" required className="tabular-mono" />
            <Input label="Display Name" value={tName} onChange={(e) => setTName(e.target.value)} placeholder="Enterprise" required />
            <Input label="Allowed Models" value={tModels} onChange={(e) => setTModels(e.target.value)} placeholder="*,claude-sonnet-4-6" className="tabular-mono" />
            <Input label="RPM Limit" type="number" value={tRpm} onChange={(e) => setTRpm(e.target.value)} className="tabular-mono" />
            <Input label="Max Concurrency" type="number" value={tConc} onChange={(e) => setTConc(e.target.value)} className="tabular-mono" />
            <Input label={ta("tierMaxAsyncTasks")} type="number" value={tAsync} onChange={(e) => setTAsync(e.target.value)} className="tabular-mono" />
            <Input label={ta("sortOrder")} type="number" value={tSort} onChange={(e) => setTSort(e.target.value)} className="tabular-mono" />
            <div className="flex items-end justify-between gap-2">
              <label className="flex h-8 items-center gap-2 text-[12px] text-secondary">
                <input type="checkbox" checked={tDefault} onChange={(e) => setTDefault(e.target.checked)} />
                <span>{ta("tierIsDefault")}</span>
              </label>
              <div className="flex items-center gap-2">
                {editTierId ? <Button type="button" size="sm" variant="ghost" onClick={() => setEditTierId(null)}>Cancel</Button> : null}
                <Button type="submit" size="sm" variant="primary" data-testid="save-tier-btn">
                  <ShieldCheck className="h-3.5 w-3.5" />
                  <span>{editTierId ? "Update Tier" : "Create Access Tier"}</span>
                </Button>
              </div>
            </div>
          </form>

          <form onSubmit={handleAssignTier} className="flex flex-wrap items-end gap-3 border-t border-hairline pt-3">
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-medium text-secondary">Assign Tier to User</label>
              <select value={ovUserId || users[0]?.id || ""} onChange={(e) => setOvUserId(e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
                {users.map((u) => <option key={u.id} value={u.id}>{u.email}</option>)}
              </select>
            </div>
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-medium text-secondary">Access Tier</label>
              <select value={ovTierId || tiers[0]?.id || ""} onChange={(e) => setOvTierId(e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
                {tiers.map((t) => <option key={t.id} value={t.id}>{t.name} ({t.slug})</option>)}
              </select>
            </div>
            <Input
              label={ta("overrideRpm")}
              type="number"
              min="1"
              value={ovRpm}
              onChange={(e) => setOvRpm(e.target.value)}
              placeholder={ta("overridePlaceholder")}
              containerClassName="w-32"
              className="tabular-mono"
            />
            <Input
              label={ta("overrideConcurrency")}
              type="number"
              min="1"
              value={ovConc}
              onChange={(e) => setOvConc(e.target.value)}
              placeholder={ta("overridePlaceholder")}
              containerClassName="w-32"
              className="tabular-mono"
            />
            <Input
              label={ta("overrideAsync")}
              type="number"
              min="1"
              value={ovAsync}
              onChange={(e) => setOvAsync(e.target.value)}
              placeholder={ta("overridePlaceholder")}
              containerClassName="w-32"
              className="tabular-mono"
            />
            <label className="flex items-center gap-2 pb-1.5 text-[12px] text-secondary">
              <input type="checkbox" checked={ovBypass} onChange={(e) => setOvBypass(e.target.checked)} />
              <span>bypass_rate_limits</span>
            </label>
            <Button type="submit" size="sm" variant="secondary">Apply User Tier</Button>
          </form>

          <DataTable columns={tierCols} rows={tiers} rowKey={(r) => r.id} className="border-0" />
        </div>
      </Panel>

      <Panel>
        <PanelHeader title="Global Virtual API Keys" />
        <div className="space-y-4 p-4">
          <form onSubmit={handleCreateAdminKey} className="grid grid-cols-1 gap-3 md:grid-cols-4">
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-medium text-secondary">Owner</label>
              <select value={keyUserId || users[0]?.id || ""} onChange={(e) => setKeyUserId(e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
                {users.map((u) => <option key={u.id} value={u.id}>{u.email}</option>)}
              </select>
            </div>
            <Input label="Key Name" value={keyName} onChange={(e) => setKeyName(e.target.value)} placeholder="ops-issued" required />
            <Input label="Allowed Models" value={keyModels} onChange={(e) => setKeyModels(e.target.value)} className="tabular-mono" />
            <Input label={`Budget Cap (${currency || "Base"})`} type="number" step="0.01" min="0" value={keyBudget} onChange={(e) => setKeyBudget(e.target.value)} placeholder="Optional" className="tabular-mono" />
            <div className="md:col-span-4 flex justify-end">
              <Button type="submit" size="sm" variant="primary">
                <KeyRound className="h-3.5 w-3.5" />
                <Plus className="h-3.5 w-3.5" />
                <span>Issue Key for User</span>
              </Button>
            </div>
          </form>
          {mintedSecret ? <CodeBlock code={mintedSecret} copyLabel="Copy Key" copiedLabel="Copied" /> : null}
          <DataTable columns={keyCols} rows={keys} rowKey={(r) => r.id} emptyMessage="No API keys issued yet." className="border-0" />
        </div>
      </Panel>
    </div>
  );
}
