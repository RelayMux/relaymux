import { KeyRound, Pause, Pencil, Play, Plus, Trash2, UserPlus } from "lucide-react";
import { useState } from "react";
import {
  Badge,
  Button,
  CodeBlock,
  DataTable,
  ModelScopeSummary,
  Panel,
  PanelHeader,
  Tooltip,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { AdminKeyEditModal } from "./AdminKeyEditModal";
import { AdminKeyIssueModal } from "./AdminKeyIssueModal";
import { adminEnumLabel } from "./adminEnums";
import { useCommerceText } from "./commerceI18n";
import { TierAssignModal } from "./TierAssignModal";
import { TierFormDrawer } from "./TierFormDrawer";
import type { AdminAccessTier, AdminApiKey, AdminModel, AdminUser } from "./types";

export function TiersKeysPanel({
  tiers,
  users,
  keys,
  models,
  currency,
  onReload,
}: {
  tiers: AdminAccessTier[];
  users: AdminUser[];
  keys: AdminApiKey[];
  models: AdminModel[];
  currency: string;
  onReload: () => Promise<void>;
}) {
  const ta = useCommerceText();
  const [tierDrawerOpen, setTierDrawerOpen] = useState(false);
  const [editTier, setEditTier] = useState<AdminAccessTier | null>(null);
  const [assignOpen, setAssignOpen] = useState(false);
  const [keyModalOpen, setKeyModalOpen] = useState(false);
  const [editingKey, setEditingKey] = useState<AdminApiKey | null>(null);
  const [mintedSecret, setMintedSecret] = useState("");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [keyBusyId, setKeyBusyId] = useState<string | null>(null);
  const [keyBusyAction, setKeyBusyAction] = useState<"toggle" | "revoke" | null>(null);

  function clearNotices() {
    setMsg("");
    setErrMsg("");
  }

  function openCreateTier() {
    clearNotices();
    setEditTier(null);
    setTierDrawerOpen(true);
  }

  function openEditTier(tier: AdminAccessTier) {
    clearNotices();
    setEditTier(tier);
    setTierDrawerOpen(true);
  }

  function closeTierDrawer() {
    setTierDrawerOpen(false);
    setEditTier(null);
  }

  async function handleTierSaved(message: string) {
    setMsg(message);
    setErrMsg("");
    setTierDrawerOpen(false);
    setEditTier(null);
    await onReload();
  }

  function openAssign() {
    clearNotices();
    setAssignOpen(true);
  }

  function closeAssign() {
    setAssignOpen(false);
  }

  async function handleAssignSaved(message: string) {
    setMsg(message);
    setErrMsg("");
    setAssignOpen(false);
    await onReload();
  }

  function openKeyModal() {
    clearNotices();
    setKeyModalOpen(true);
  }

  function closeKeyModal() {
    setKeyModalOpen(false);
  }

  async function handleKeyIssued(secret: string, message: string) {
    setMintedSecret(secret);
    setMsg(message);
    setErrMsg("");
    setKeyModalOpen(false);
    await onReload();
  }

  async function handleKeySaved() {
    setEditingKey(null);
    setMsg(ta("commerceKeyUpdatedMsg"));
    await onReload();
  }

  async function handleToggleKey(key: AdminApiKey) {
    if (key.status === "revoked" || keyBusyId !== null) return;
    const target = key.status === "active" ? "disabled" : "active";
    const displayName = key.name || ta("untitled");
    setMsg("");
    setErrMsg("");
    setKeyBusyId(key.id);
    setKeyBusyAction("toggle");
    try {
      await apiRequest<{ id: string; status: string }>(
        `/api/v1/admin/keys/${encodeURIComponent(key.id)}/status`,
        { method: "PUT", body: { status: target } },
      );
      const doneKey =
        target === "disabled" ? "commerceKeyPausedMsg" : "commerceKeyResumedMsg";
      setMsg(ta(doneKey).replace("{name}", displayName));
      await onReload();
    } catch (err) {
      setErrMsg(
        err instanceof ApiError ? err.message : ta("commerceKeyStatusFailed"),
      );
    } finally {
      setKeyBusyId(null);
      setKeyBusyAction(null);
    }
  }

  async function handleRevokeKey(key: AdminApiKey) {
    if (key.status === "revoked" || keyBusyId !== null) return;
    const displayName = key.name || ta("untitled");
    setMsg("");
    setErrMsg("");
    setKeyBusyId(key.id);
    setKeyBusyAction("revoke");
    try {
      await apiRequest(`/api/v1/admin/keys/${encodeURIComponent(key.id)}`, {
        method: "DELETE",
      });
      setMsg(ta("commerceKeyRevokedMsg").replace("{name}", displayName));
      await onReload();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("keyRevokeFailed"));
    } finally {
      setKeyBusyId(null);
      setKeyBusyAction(null);
    }
  }

  const tierCols: ColumnDef<AdminAccessTier>[] = [
    {
      key: "name",
      header: ta("accessTierLabel"),
      sortable: true,
      sortValue: (r) => r.name,
      cell: (r) => (
        <span className="font-medium text-arco-text-1">
          {r.name} ({r.slug}){r.is_default ? ta("defaultSuffix") : ""}
        </span>
      ),
    },
    {
      key: "models",
      header: ta("allowedModelsLabel"),
      cell: (r) => <ModelScopeSummary patterns={r.allowed_models} />,
    },
    {
      key: "rpm",
      header: ta("rpmConcAsyncCol"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.rpm_limit,
      cell: (r) =>
        `${r.rpm_limit} / ${r.max_concurrency} / ${r.max_async_tasks} · #${r.sort_order}`,
    },
    {
      key: "edit",
      header: "",
      align: "right",
      hideable: false,
      cell: (r) => (
        <Button size="sm" variant="ghost" onClick={() => openEditTier(r)}>
          {ta("edit")}
        </Button>
      ),
    },
  ];

  const keyCols: ColumnDef<AdminApiKey>[] = [
    {
      key: "name",
      header: ta("nameLabel"),
      sortable: true,
      sortValue: (r) => r.name || "",
      cell: (r) => (
        <span className="font-medium text-arco-text-1">
          {r.name || ta("untitled")}
        </span>
      ),
    },
    {
      key: "user",
      header: ta("logsUserId"),
      mono: true,
      cell: (r) => <span className="text-[12px] text-arco-text-2">{r.user_id}</span>,
    },
    {
      key: "prefix",
      header: ta("keyPrefixCol"),
      mono: true,
      cell: (r) => `${r.key_prefix}...`,
    },
    {
      key: "allowed_ips",
      header: ta("commerceKeyIPAllowlist"),
      cell: ({ allowed_ips }) => allowed_ips?.length ? (
        <Tooltip content={ta("commerceKeyIPRuleCount").replace("{count}", String(allowed_ips.length))} trigger={["hover", "focus"]}>
          <span className="tabular-mono" tabIndex={0}>{allowed_ips[0]}</span>
        </Tooltip>
      ) : <Badge>{ta("commerceKeyIPUnrestricted")}</Badge>,
    },
    {
      key: "budget",
      header: ta("spentCapCol"),
      mono: true,
      align: "right",
      cell: (r) =>
        r.budget_micro !== null
          ? `${formatMicroAmount(r.spent_micro, currency)} / ${formatMicroAmount(r.budget_micro, currency)}`
          : `${formatMicroAmount(r.spent_micro, currency)} / ${ta("unlimited")}`,
    },
    {
      key: "status",
      header: ta("statusCol"),
      align: "right",
      sortable: true,
      sortValue: (r) => r.status,
      cell: (r) => (
        <Badge
          tone={
            r.status === "active"
              ? "healthy"
              : r.status === "disabled"
                ? "warning"
                : "neutral"
          }
        >
          {adminEnumLabel(ta, r.status)}
        </Badge>
      ),
    },
    {
      key: "act",
      header: "",
      align: "right",
      hideable: false,
      cell: (r) => {
        if (r.status === "revoked") return null;
        const displayName = r.name || ta("untitled");
        const active = r.status === "active";
        const rowBusy = keyBusyId === r.id;
        return (
          <div className="flex items-center justify-end gap-1">
            <Button
              size="sm"
              variant="ghost"
              disabled={keyBusyId !== null}
              aria-label={ta("commerceKeyEditAria").replace("{name}", displayName)}
              title={ta("edit")}
              data-testid="admin-key-edit"
              onClick={() => {
                clearNotices();
                setEditingKey(r);
              }}
            >
              <Pencil className="h-3.5 w-3.5" />
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={keyBusyId !== null}
              loading={rowBusy && keyBusyAction === "toggle"}
              aria-label={(active
                ? ta("commerceKeyPauseAria")
                : ta("commerceKeyResumeAria")
              ).replace("{name}", displayName)}
              title={active ? ta("commerceKeyPauseBtn") : ta("commerceKeyResumeBtn")}
              data-testid="admin-key-toggle"
              onClick={() => void handleToggleKey(r)}
            >
              {active ? (
                <Pause className="h-3.5 w-3.5" />
              ) : (
                <Play className="h-3.5 w-3.5" />
              )}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              disabled={keyBusyId !== null}
              loading={rowBusy && keyBusyAction === "revoke"}
              aria-label={ta("revokeBtn")}
              title={ta("commerceKeyRevokeAria").replace("{name}", displayName)}
              onClick={() => void handleRevokeKey(r)}
            >
              <Trash2 className="h-3.5 w-3.5 text-arco-danger-6" />
            </Button>
          </div>
        );
      },
    },
  ];

  return (
    <div className="space-y-6">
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

      <Panel>
        <PanelHeader
          title={ta("tiersPanelTitle")}
          action={
            <>
              <Button
                size="sm"
                variant="secondary"
                disabled={users.length === 0 || tiers.length === 0}
                onClick={openAssign}
              >
                <UserPlus className="h-3.5 w-3.5" />
                <span>{ta("commerceAssignTierCta")}</span>
              </Button>
              <Button
                size="sm"
                variant="primary"
                onClick={openCreateTier}
                data-testid="create-tier"
              >
                <Plus className="h-3.5 w-3.5" />
                <span>{ta("commerceNewTierBtn")}</span>
              </Button>
            </>
          }
        />
        <div className="p-4 md:p-5">
          <DataTable
            columns={tierCols}
            rows={tiers}
            rowKey={(r) => r.id}
            framed={false}
            enableColumnToggle
            pageSizeOptions={[20, 50, 100]}
          />
        </div>
      </Panel>

      <Panel>
        <PanelHeader
          title={ta("globalKeysTitle")}
          action={
            <Button
              size="sm"
              variant="primary"
              disabled={users.length === 0}
              onClick={openKeyModal}
              data-testid="issue-admin-key"
            >
              <KeyRound className="h-3.5 w-3.5" />
              <span>{ta("issueKeyBtn")}</span>
            </Button>
          }
        />
        <div className="space-y-4 p-4 md:p-5">
          {mintedSecret ? (
            <section className="rounded-arco-large bg-arco-warning-light-1 p-4">
              <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="min-w-0">
                  <h3 className="text-[14px] font-semibold text-arco-text-1">
                    {ta("keyIssuedMsg")}
                  </h3>
                  <p className="mt-1 text-[13px] text-arco-text-2">
                    {ta("commerceKeySecretOneTime")}
                  </p>
                </div>
                <Button size="sm" variant="ghost" onClick={() => setMintedSecret("")}>
                  {ta("close")}
                </Button>
              </div>
              <div className="mt-3">
                <CodeBlock
                  code={mintedSecret}
                  copyLabel={ta("copyKeyLabel")}
                  copiedLabel={ta("copiedLabel")}
                />
              </div>
            </section>
          ) : null}
          <DataTable
            columns={keyCols}
            rows={keys}
            rowKey={(r) => r.id}
            emptyMessage={ta("keysEmpty")}
            framed={false}
            enableColumnToggle
            pageSizeOptions={[20, 50, 100]}
          />
        </div>
      </Panel>

      <TierFormDrawer
        open={tierDrawerOpen}
        tier={editTier}
        models={models}
        onClose={closeTierDrawer}
        onSaved={handleTierSaved}
      />
      <TierAssignModal
        open={assignOpen}
        users={users}
        tiers={tiers}
        onClose={closeAssign}
        onSaved={handleAssignSaved}
      />
      <AdminKeyIssueModal
        open={keyModalOpen}
        users={users}
        models={models}
        currency={currency}
        onClose={closeKeyModal}
        onIssued={handleKeyIssued}
      />
      {editingKey ? (
        <AdminKeyEditModal
          key={editingKey.id}
          keyItem={editingKey}
          models={models}
          currency={currency}
          onClose={() => setEditingKey(null)}
          onSaved={handleKeySaved}
        />
      ) : null}
    </div>
  );
}
