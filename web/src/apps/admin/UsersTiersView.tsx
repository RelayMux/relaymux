import { UserPlus } from "lucide-react";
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
import { Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { useReferenceMoney } from "@/lib/display-currency-context";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel } from "./adminEnums";
import { useCommerceText } from "./commerceI18n";
import { TiersKeysPanel } from "./TiersKeysPanel";
import { UserDetailDrawer } from "./UserDetailDrawer";
import type { AdminAccessTier, AdminApiKey, AdminModel, AdminUser } from "./types";

export function UsersTiersView({ currentUserId }: { currentUserId: string }) {
  const ta = useCommerceText();
  const referenceMoney = useReferenceMoney();
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [tiers, setTiers] = useState<AdminAccessTier[]>([]);
  const [keys, setKeys] = useState<AdminApiKey[]>([]);
  const [models, setModels] = useState<AdminModel[]>([]);
  const [currency, setCurrency] = useState("");
  const [selectedUserId, setSelectedUserId] = useState<string | null>(null);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [creating, setCreating] = useState(false);
  const [createErr, setCreateErr] = useState("");
  const [newEmail, setNewEmail] = useState("");
  const [newPass, setNewPass] = useState("");
  const [newRole, setNewRole] = useState<"user" | "admin">("user");
  const [newBal, setNewBal] = useState("0");
  const [roleFilter, setRoleFilter] = useState("all");
  const [statusFilter, setStatusFilter] = useState("all");

  const load = useCallback(async () => {
    try {
      const [uRes, tRes, kRes, mRes, sRes] = await Promise.all([
        apiRequest<{ data: AdminUser[] }>("/api/v1/admin/users"),
        apiRequest<{ data: AdminAccessTier[] }>("/api/v1/admin/tiers"),
        apiRequest<{ data: AdminApiKey[] }>("/api/v1/admin/keys"),
        apiRequest<{ data: AdminModel[] }>("/api/v1/admin/models"),
        apiRequest<{ settings: { base_currency: string } }>("/api/v1/admin/settings"),
      ]);
      setUsers(uRes.data ?? []);
      setTiers(tRes.data ?? []);
      setKeys(kRes.data ?? []);
      setModels(mRes.data ?? []);
      setCurrency(sRes.settings?.base_currency || "");
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("commerceLoadFailed"));
    }
  }, [ta]);

  useEffect(() => {
    void load();
  }, [load]);

  function resetCreateDraft() {
    setNewEmail("");
    setNewPass("");
    setNewRole("user");
    setNewBal("0");
  }

  function openCreate() {
    setMsg("");
    setErrMsg("");
    setCreateErr("");
    resetCreateDraft();
    setCreateOpen(true);
  }

  function closeCreate() {
    if (creating) return;
    setCreateOpen(false);
    setCreateErr("");
    resetCreateDraft();
  }

  async function handleCreateUser(e: FormEvent) {
    e.preventDefault();
    if (creating) return;
    setErrMsg("");
    setMsg("");
    setCreateErr("");
    setCreating(true);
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
      resetCreateDraft();
      setMsg(ta("userCreatedMsg"));
      setCreateOpen(false);
      await load();
    } catch (err) {
      setCreateErr(err instanceof ApiError ? err.message : ta("userCreateFailed"));
    } finally {
      setCreating(false);
    }
  }

  function resetFilters() {
    setRoleFilter("all");
    setStatusFilter("all");
  }

  const hasActiveFilters = roleFilter !== "all" || statusFilter !== "all";
  const filteredUsers = users.filter(
    (u) =>
      (roleFilter === "all" || u.role === roleFilter) &&
      (statusFilter === "all" || u.status === statusFilter),
  );

  const userCols: ColumnDef<AdminUser>[] = [
    {
      key: "email",
      header: ta("emailLabel"),
      sortable: true,
      sortValue: (r) => r.email,
      cell: (r) => <span className="font-medium text-fg">{r.email}</span>,
    },
    {
      key: "role",
      header: ta("roleLabel"),
      sortable: true,
      sortValue: (r) => r.role,
      cell: (r) => (
        <Badge tone={r.role === "admin" ? "accent" : "neutral"}>
          {adminEnumLabel(ta, r.role)}
        </Badge>
      ),
    },
    {
      key: "status",
      header: ta("statusCol"),
      sortable: true,
      sortValue: (r) => r.status,
      cell: (r) => (
        <Badge tone={r.status === "active" ? "healthy" : "neutral"}>
          {adminEnumLabel(ta, r.status)}
        </Badge>
      ),
    },
    {
      key: "bal",
      header: ta("balanceLabel"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.balance_micro,
      cell: (r) => referenceMoney(r.balance_micro, currency),
    },
    {
      key: "held",
      header: ta("heldLabel"),
      mono: true,
      align: "right",
      cell: (r) => referenceMoney(r.held_micro, currency),
    },
    {
      key: "totp",
      header: ta("twoFactorLabel"),
      align: "right",
      cell: (r) => (
        <Badge tone={r.totp_enabled ? "healthy" : "neutral"}>
          {r.totp_enabled ? ta("stateOn") : ta("stateOff")}
        </Badge>
      ),
    },
  ];

  return (
    <div className="w-full min-w-0 space-y-6 px-6 pt-3 pb-6">
      <AdminPageHeader section="users" />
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

      <Tabs defaultValue="users">
        <TabsList>
          <TabsTrigger value="users">{ta("usersTabUsers")}</TabsTrigger>
          <TabsTrigger value="tiers">{ta("usersTabTiers")}</TabsTrigger>
        </TabsList>

        <TabsContent value="users" className="space-y-4">
          <Panel>
            <PanelHeader
              title={ta("usersPanelTitle")}
              action={
                <>
                  <span className="text-[12px] text-fg-2">
                    {ta("accountsCount").replace("{count}", String(users.length))}
                  </span>
                  <Button
                    size="sm"
                    variant="primary"
                    onClick={openCreate}
                    data-testid="create-user"
                  >
                    <UserPlus className="h-3.5 w-3.5" />
                    <span>{ta("createAccountTitle")}</span>
                  </Button>
                </>
              }
            />
            <div className="space-y-4 p-4 md:p-5">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Select
                  id="users-filter-role"
                  label={ta("roleLabel")}
                  value={roleFilter}
                  onChange={setRoleFilter}
                >
                  <SelectOption value="all">{ta("logsAll")}</SelectOption>
                  <SelectOption value="user">{adminEnumLabel(ta, "user")}</SelectOption>
                  <SelectOption value="admin">{adminEnumLabel(ta, "admin")}</SelectOption>
                </Select>
                <Select
                  id="users-filter-status"
                  label={ta("statusCol")}
                  value={statusFilter}
                  onChange={setStatusFilter}
                >
                  <SelectOption value="all">{ta("logsAll")}</SelectOption>
                  <SelectOption value="active">{adminEnumLabel(ta, "active")}</SelectOption>
                  <SelectOption value="disabled">{adminEnumLabel(ta, "disabled")}</SelectOption>
                </Select>
              </div>
              <DataTable
                columns={userCols}
                rows={filteredUsers}
                rowKey={(r) => r.id}
                selectedKey={selectedUserId ?? undefined}
                onRowSelect={(row) => setSelectedUserId(row.id)}
                emptyMessage={ta("usersEmpty")}
                framed={false}
                enableColumnToggle
                pageSizeOptions={[20, 50, 100]}
                onResetFilters={resetFilters}
                hasActiveFilters={hasActiveFilters}
              />
            </div>
          </Panel>
        </TabsContent>

        <TabsContent value="tiers">
          <TiersKeysPanel
            tiers={tiers}
            users={users}
            keys={keys}
            models={models}
            currency={currency}
            onReload={load}
          />
        </TabsContent>
      </Tabs>

      <Modal
        open={createOpen}
        onOpenChange={(open) => {
          if (!open) closeCreate();
        }}
        title={ta("createAccountTitle")}
        description={ta("commerceUserModalDesc")}
        maxWidthClass="max-w-[560px]"
        footer={
          <>
            <Button variant="ghost" disabled={creating} onClick={closeCreate}>
              {ta("cancel")}
            </Button>
            <Button
              type="submit"
              form="create-user-form"
              variant="primary"
              loading={creating}
            >
              {ta("createAccountTitle")}
            </Button>
          </>
        }
      >
        {createErr ? (
          <div
            role="alert"
            className="mb-4 rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg"
          >
            {createErr}
          </div>
        ) : null}
        <form id="create-user-form" onSubmit={handleCreateUser} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Input
            id="new-user-email"
            label={ta("emailLabel")}
            type="email"
            value={newEmail}
            onChange={(e) => setNewEmail(e.target.value)}
            placeholder={ta("commerceUserEmailPlaceholder")}
            required
            containerClassName="sm:col-span-2"
          />
          <Input
            id="new-user-password"
            label={ta("passwordLabel")}
            type="password"
            value={newPass}
            onChange={(e) => setNewPass(e.target.value)}
            placeholder={ta("passwordMinPlaceholder")}
            required
          />
          <Select
            id="new-user-role"
            label={ta("roleLabel")}
            value={newRole}
            onChange={(value) => setNewRole(value as "user" | "admin")}
          >
            <SelectOption value="user">{adminEnumLabel(ta, "user")}</SelectOption>
            <SelectOption value="admin">{adminEnumLabel(ta, "admin")}</SelectOption>
          </Select>
          <Input
            id="new-user-balance"
            label={ta("initialBalanceLabel").replace("{cur}", currency || ta("currencyBase"))}
            type="number"
            step="0.01"
            min="0"
            value={newBal}
            onChange={(e) => setNewBal(e.target.value)}
            className="tabular-mono"
            containerClassName="sm:col-span-2"
          />
        </form>
      </Modal>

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
