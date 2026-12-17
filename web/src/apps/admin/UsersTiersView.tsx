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
      setMsg("Account created.");
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to create user");
    }
  }

  const userCols: ColumnDef<AdminUser>[] = [
    {
      key: "email",
      header: "Email",
      mono: true,
      cell: (r) => <span className="font-medium text-primary">{r.email}</span>,
    },
    {
      key: "role",
      header: "Role",
      cell: (r) => <Badge tone={r.role === "admin" ? "accent" : "neutral"}>{r.role}</Badge>,
    },
    {
      key: "status",
      header: "Status",
      cell: (r) => (
        <Badge tone={r.status === "active" ? "healthy" : "neutral"}>{r.status}</Badge>
      ),
    },
    {
      key: "bal",
      header: "Balance",
      mono: true,
      align: "right",
      cell: (r) => formatMicroAmount(r.balance_micro, currency),
    },
    {
      key: "held",
      header: "Held",
      mono: true,
      align: "right",
      cell: (r) => formatMicroAmount(r.held_micro, currency),
    },
    {
      key: "totp",
      header: "2FA",
      align: "right",
      cell: (r) => (
        <Badge tone={r.totp_enabled ? "healthy" : "neutral"}>{r.totp_enabled ? "On" : "Off"}</Badge>
      ),
    },
  ];

  return (
    <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
      {msg ? (
        <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}

      <Tabs defaultValue="users">
        <TabsList>
          <TabsTrigger value="users">{ta("usersTabUsers")}</TabsTrigger>
          <TabsTrigger value="tiers">Access Tiers &amp; Keys</TabsTrigger>
        </TabsList>

        <TabsContent value="users" className="space-y-5">
          <Panel className="p-5">
            <div className="flex items-center gap-2">
              <UserPlus className="h-4 w-4 text-accent" />
              <h2 className="text-[14px] font-medium text-primary">Create Account</h2>
            </div>
            <form onSubmit={handleCreateUser} className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-4">
              <Input
                label="Email"
                type="email"
                value={newEmail}
                onChange={(e) => setNewEmail(e.target.value)}
                placeholder="dev@company.com"
                required
              />
              <Input
                label="Password"
                type="password"
                value={newPass}
                onChange={(e) => setNewPass(e.target.value)}
                placeholder="Min 8 chars"
                required
              />
              <div className="flex flex-col gap-1.5">
                <label htmlFor="new-user-role" className="text-[12px] font-medium text-secondary">Role</label>
                <select
                  id="new-user-role"
                  value={newRole}
                  onChange={(e) => setNewRole(e.target.value as "user" | "admin")}
                  className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
                >
                  <option value="user">user</option>
                  <option value="admin">admin</option>
                </select>
              </div>
              <Input
                label={`Initial Balance (${currency || "Base"})`}
                type="number"
                step="0.01"
                min="0"
                value={newBal}
                onChange={(e) => setNewBal(e.target.value)}
                className="tabular-mono"
              />
              <div className="flex justify-end md:col-span-4">
                <Button type="submit" variant="primary" size="sm">Create Account</Button>
              </div>
            </form>
          </Panel>

          <Panel>
            <PanelHeader
              title="Users · Click a user to inspect tier, ledger, keys, and usage"
              action={
                <span className="text-[12px] text-tertiary tabular-mono">{users.length} accounts</span>
              }
            />
            <div className="p-3">
              <DataTable
                columns={userCols}
                rows={users}
                rowKey={(r) => r.id}
                selectedKey={selectedUserId ?? undefined}
                onRowSelect={(row) => setSelectedUserId(row.id)}
                emptyMessage="No user accounts yet."
                className="border-0"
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
