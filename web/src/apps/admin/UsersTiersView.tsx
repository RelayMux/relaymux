import { UserPlus } from "lucide-react";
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
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import { TiersKeysPanel } from "./TiersKeysPanel";
import { UserDetailDrawer } from "./UserDetailDrawer";
import type { AdminAccessTier, AdminApiKey, AdminUser } from "./types";

export function UsersTiersView({ currentUserId }: { currentUserId: string }) {
  const ta = useAdminText();
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [tiers, setTiers] = useState<AdminAccessTier[]>([]);
  const [keys, setKeys] = useState<AdminApiKey[]>([]);
  const [currency, setCurrency] = useState("");
  const [selectedUserId, setSelectedUserId] = useState<string | null>(null);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const [newEmail, setNewEmail] = useState("");
  const [newPass, setNewPass] = useState("");
  const [newRole, setNewRole] = useState<"user" | "admin">("user");
  const [newBal, setNewBal] = useState("0");

  const load = useCallback(async () => {
    const [uRes, tRes, kRes, sRes] = await Promise.all([
      apiRequest<{ data: AdminUser[] }>("/api/v1/admin/users"),
      apiRequest<{ data: AdminAccessTier[] }>("/api/v1/admin/tiers"),
      apiRequest<{ data: AdminApiKey[] }>("/api/v1/admin/keys"),
      apiRequest<{ settings: { base_currency: string } }>("/api/v1/admin/settings"),
    ]);
    setUsers(uRes.data ?? []);
    setTiers(tRes.data ?? []);
    setKeys(kRes.data ?? []);
    setCurrency(sRes.settings?.base_currency || "");
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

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
      setMsg(ta("userCreatedMsg"));
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("userCreateFailed"));
    }
  }

  const userCols: ColumnDef<AdminUser>[] = [
    {
      key: "email",
      header: ta("emailLabel"),
      cell: (r) => <span className="font-medium text-primary">{r.email}</span>,
    },
    {
      key: "role",
      header: ta("roleLabel"),
      cell: (r) => <Badge tone={r.role === "admin" ? "accent" : "neutral"}>{adminEnumLabel(ta, r.role)}</Badge>,
    },
    {
      key: "status",
      header: ta("statusCol"),
      cell: (r) => (
        <Badge tone={r.status === "active" ? "healthy" : "neutral"}>{adminEnumLabel(ta, r.status)}</Badge>
      ),
    },
    {
      key: "bal",
      header: ta("balanceLabel"),
      mono: true,
      align: "right",
      cell: (r) => formatMicroAmount(r.balance_micro, currency),
    },
    {
      key: "held",
      header: ta("heldLabel"),
      mono: true,
      align: "right",
      cell: (r) => formatMicroAmount(r.held_micro, currency),
    },
    {
      key: "totp",
      header: ta("twoFactorLabel"),
      align: "right",
      cell: (r) => (
        <Badge tone={r.totp_enabled ? "healthy" : "neutral"}>{r.totp_enabled ? ta("stateOn") : ta("stateOff")}</Badge>
      ),
    },
  ];

  return (
    <div className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader section="users" />
      {msg ? (
        <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[14px] text-healthy">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">
          {errMsg}
        </div>
      ) : null}

      <Tabs defaultValue="users">
        <TabsList>
          <TabsTrigger value="users">{ta("usersTabUsers")}</TabsTrigger>
          <TabsTrigger value="tiers">{ta("usersTabTiers")}</TabsTrigger>
        </TabsList>

        <TabsContent value="users" className="space-y-6">
          <Panel className="p-5">
            <div className="flex items-center gap-2">
              <UserPlus className="h-4 w-4 text-accent" />
              <h2 className="text-[16px] font-semibold text-primary">{ta("createAccountTitle")}</h2>
            </div>
            <form onSubmit={handleCreateUser} className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-4">
              <Input
                label={ta("emailLabel")}
                type="email"
                value={newEmail}
                onChange={(e) => setNewEmail(e.target.value)}
                placeholder="dev@company.com"
                required
              />
              <Input
                label={ta("passwordLabel")}
                type="password"
                value={newPass}
                onChange={(e) => setNewPass(e.target.value)}
                placeholder={ta("passwordMinPlaceholder")}
                required
              />
              <div className="flex flex-col gap-1.5">
                <label htmlFor="new-user-role" className="text-[12px] font-medium text-secondary">{ta("roleLabel")}</label>
                <select
                  id="new-user-role"
                  value={newRole}
                  onChange={(e) => setNewRole(e.target.value as "user" | "admin")}
                  className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
                >
                  <option value="user">{adminEnumLabel(ta, "user")}</option>
                  <option value="admin">{adminEnumLabel(ta, "admin")}</option>
                </select>
              </div>
              <Input
                label={ta("initialBalanceLabel").replace("{cur}", currency || ta("currencyBase"))}
                type="number"
                step="0.01"
                min="0"
                value={newBal}
                onChange={(e) => setNewBal(e.target.value)}
                className="tabular-mono"
              />
              <div className="flex justify-end md:col-span-4">
                <Button type="submit" variant="primary" size="sm">{ta("createAccountTitle")}</Button>
              </div>
            </form>
          </Panel>

          <Panel>
            <PanelHeader
              title={ta("usersPanelTitle")}
              action={
                <span className="text-[12px] text-tertiary">{ta("accountsCount").replace("{count}", String(users.length))}</span>
              }
            />
            <div className="overflow-x-auto p-4 md:p-5">
              <DataTable
                columns={userCols}
                rows={users}
                rowKey={(r) => r.id}
                selectedKey={selectedUserId ?? undefined}
                onRowSelect={(row) => setSelectedUserId(row.id)}
                emptyMessage={ta("usersEmpty")}
                framed={false}
              />
            </div>
          </Panel>
        </TabsContent>

        <TabsContent value="tiers">
          <TiersKeysPanel tiers={tiers} users={users} keys={keys} currency={currency} onReload={load} />
        </TabsContent>
      </Tabs>

      <UserDetailDrawer
        userId={selectedUserId}
        currentUserId={currentUserId}
        tiers={tiers}
        currency={currency}
        onClose={() => setSelectedUserId(null)}
        onChanged={load}
      />
    </div>
  );
}
