import { useReferenceMoney } from "@/lib/display-currency-context";
import { Check, Copy, Pause, Pencil, Play, Plus, Trash2 } from "lucide-react";
import { type FormEvent, useEffect, useMemo, useRef, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Drawer,
  Input,
  ModelScopePicker,
  ModelScopeSummary,
  StatusDot,
  TextArea,
  Tooltip,
  useToast,
  type ColumnDef,
  type ModelScopeOption,
} from "@/components/ui";
import { PageHeader } from "@/components/ui/pro-layout";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { ApiError, apiRequest } from "@/lib/api";
import { parseAllowedIPsInput } from "@/lib/ip-allowlist";
import { PortalEditKeyModal } from "./PortalEditKeyModal";
import { PortalMintedKeyDialog } from "./PortalMintedKeyDialog";
import { statusLabel, TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
import type { PortalWorkspaceModel } from "./portal-workspace";
import type { PortalApiKey, PortalKeyStatusResult } from "./types";

export function PortalKeysSection({
  keys,
  models,
  currency,
  onReload,
}: {
  keys: PortalApiKey[];
  models: PortalWorkspaceModel[];
  currency: string;
  onReload: () => Promise<void>;
}) {
  const { t } = useI18n();
  const referenceMoney = useReferenceMoney();
  const tx = useSurfaceText();
  const { pushToast } = useToast();
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [allowedModels, setAllowedModels] = useState<string[]>(["*"]);
  const [allowedIPs, setAllowedIPs] = useState("");
  const [budgetInput, setBudgetInput] = useState("");
  const [rpmInput, setRpmInput] = useState("");
  const [mintedSecret, setMintedSecret] = useState<string | null>(null);
  const creatingRef = useRef(false);
  const [busy, setBusy] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const [tableError, setTableError] = useState("");
  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [copyingId, setCopyingId] = useState<string | null>(null);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const copyTimerRef = useRef<number | null>(null);
  const [statusOverrides, setStatusOverrides] = useState<Record<string, string>>({});
  const [editingKey, setEditingKey] = useState<PortalApiKey | null>(null);
  const effectiveKeys = keys.map((key) =>
    statusOverrides[key.id] ? { ...key, status: statusOverrides[key.id] } : key,
  );
  const modelOptions = useMemo<ModelScopeOption[]>(
    () =>
      models
        .filter((m) => m.available !== false)
        .map((m) => ({
          id: m.id,
          displayName: m.display_name,
          modality: m.modality,
          accessMode: m.access_mode,
        })),
    [models],
  );

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    };
  }, []);

  useEffect(() => {
    setStatusOverrides((prev) => {
      const ids = Object.keys(prev);
      if (ids.length === 0) return prev;
      const serverIds = new Set(keys.map((key) => key.id));
      let changed = false;
      const next = { ...prev };
      for (const id of ids) {
        if (serverIds.has(id)) {
          delete next[id];
          changed = true;
        }
      }
      return changed ? next : prev;
    });
  }, [keys]);

  async function handleCreate(e: FormEvent) {
    e.preventDefault();
    if (creatingRef.current) return;
    creatingRef.current = true;
    setErrorMsg("");
    setBusy(true);
    try {
      const budgetMicro = budgetInput.trim() !== "" ? Math.round(Number(budgetInput) * 1_000_000) : null;
      const rpmLimit = rpmInput.trim() !== "" ? Number(rpmInput) : null;
      const res = await apiRequest<{ key: PortalApiKey; secret: string }>("/api/v1/portal/keys", {
        method: "POST",
        body: {
          name: name.trim() || "default-key",
          allowed_models: allowedModels.length > 0 ? allowedModels : ["*"],
          allowed_ips: parseAllowedIPsInput(allowedIPs),
          rpm_limit: rpmLimit && rpmLimit > 0 ? rpmLimit : null,
          budget_micro: budgetMicro !== null && budgetMicro >= 0 ? budgetMicro : null,
        },
      });
      setMintedSecret(res.secret);
      setCreateOpen(false);
      setName("");
      setAllowedModels(["*"]);
      setAllowedIPs("");
      setBudgetInput("");
      setRpmInput("");
      try {
        await onReload();
      } catch {
        // Key issuance succeeded and the one-time secret is already shown; don't misreport a list refresh failure.
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 400 && err.message.includes("allowed_ips")) {
        setErrorMsg(t("portal.keyAllowedIPsInvalid"));
      } else {
        setErrorMsg(err instanceof ApiError ? err.message : t("portal.keyCreateFailed"));
      }
    } finally {
      creatingRef.current = false;
      setBusy(false);
    }
  }

  async function handleRevoke(id: string) {
    setTableError("");
    try {
      await apiRequest<{ ok: boolean }>(`/api/v1/portal/keys/${id}`, { method: "DELETE" });
      await onReload();
    } catch (err) {
      setTableError(err instanceof ApiError ? err.message : t("portal.keyRevokeFailed"));
    }
  }

  async function handleToggleStatus(key: PortalApiKey) {
    if (key.status !== "active" && key.status !== "disabled") return;
    const nextStatus = key.status === "active" ? "disabled" : "active";
    setTableError("");
    setTogglingId(key.id);
    try {
      const res = await apiRequest<PortalKeyStatusResult>(
        `/api/v1/portal/keys/${encodeURIComponent(key.id)}/status`,
        { method: "PUT", body: { status: nextStatus } },
      );
      setStatusOverrides((prev) => ({ ...prev, [res.id]: res.status }));
      try {
        await onReload();
      } catch {
        // Keep the server-confirmed response state if workspace refresh fails.
      }
    } catch (err) {
      setTableError(err instanceof ApiError ? err.message : tx("surface.keyStatusUpdateFailed"));
    } finally {
      setTogglingId(null);
    }
  }

  async function handleCopySecret(key: PortalApiKey) {
    if (key.status === "revoked" || !key.copyable || copyingId !== null) return;
    setTableError("");
    setCopyingId(key.id);
    try {
      const res = await apiRequest<{ id: string; secret: string }>(
        `/api/v1/portal/keys/${encodeURIComponent(key.id)}/secret`,
      );
      if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
        try {
          await navigator.clipboard.writeText(res.secret);
          setCopiedId(key.id);
          pushToast({ title: t("common.copied"), tone: "healthy" });
          if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
          copyTimerRef.current = window.setTimeout(() => setCopiedId(null), 2000);
          return;
        } catch {
          // Fall back to the selectable dialog when clipboard permissions block automatic write.
        }
      }
      setMintedSecret(res.secret);
    } catch (err) {
      setTableError(err instanceof ApiError ? err.message : t("portal.copyKeyFailed"));
    } finally {
      setCopyingId(null);
    }
  }

  const columns: ColumnDef<PortalApiKey>[] = [
    {
      key: "name",
      header: t("portal.colName"),
      sortable: true,
      sortValue: (r) => r.name || t("portal.untitled"),
      cell: (r) => <span className="font-medium text-fg">{r.name || t("portal.untitled")}</span>,
    },
    {
      key: "prefix",
      header: t("portal.colKeyPrefix"),
      sortable: true,
      sortValue: (r) => r.key_prefix,
      cell: (r) => {
        const displayName = r.name || t("portal.untitled");
        const isRevoked = r.status === "revoked";
        const isCopied = copiedId === r.id;
        return (
          <div className="inline-flex items-center gap-1.5">
            <span className="text-fg-2 tabular-mono">{r.key_prefix}...</span>
            {!isRevoked ? (
              r.copyable ? (
                <Tooltip content={isCopied ? t("common.copied") : t("portal.copyKeyBtn")}>
                  <span className="inline-flex">
                    <Button
                      type="button"
                      size="icon"
                      variant="ghost"
                      disabled={copyingId === r.id}
                      onClick={() => void handleCopySecret(r)}
                      aria-label={`${t("portal.copyKeyBtn")} ${displayName}`}
                      title={isCopied ? t("common.copied") : t("portal.copyKeyBtn")}
                      data-testid="portal-key-copy"
                      className="h-6 w-6"
                    >
                      {isCopied ? (
                        <Check className="h-3.5 w-3.5 text-positive-fg" />
                      ) : (
                        <Copy className="h-3.5 w-3.5 text-fg-3" />
                      )}
                    </Button>
                  </span>
                </Tooltip>
              ) : (
                <Tooltip content={t("portal.copyKeyLegacyTip")}>
                  <span className="inline-flex">
                    <Button
                      type="button"
                      size="icon"
                      variant="ghost"
                      disabled
                      aria-label={t("portal.copyKeyLegacyTip")}
                      data-testid="portal-key-copy-disabled"
                      className="h-6 w-6 opacity-50"
                    >
                      <Copy className="h-3.5 w-3.5 text-fg-3" />
                    </Button>
                  </span>
                </Tooltip>
              )
            ) : null}
          </div>
        );
      },
    },
    {
      key: "scopes",
      header: t("portal.keyModels"),
      sortable: true,
      sortValue: (r) => r.allowed_models.join(","),
      cell: (r) => <ModelScopeSummary patterns={r.allowed_models} />,
    },
    {
      key: "allowed_ips",
      header: t("portal.keyIPAllowlist"),
      cell: ({ allowed_ips }) => allowed_ips?.length ? (
        <Tooltip content={t("portal.keyIPRuleCount").replace("{count}", String(allowed_ips.length))} trigger={["hover", "focus"]}>
          <span className="tabular-mono" tabIndex={0}>{allowed_ips[0]}</span>
        </Tooltip>
      ) : <Badge>{t("portal.keyIPUnrestricted")}</Badge>,
    },
    {
      key: "budget",
      header: t("portal.colSpendCap"),
      sortable: true,
      sortValue: (r) => r.spent_micro,
      align: "right",
      cell: (r) => (
        <span className="whitespace-nowrap">
          <span className="tabular-mono">{referenceMoney(r.spent_micro, currency)}</span>
          <span className="text-fg-3"> / </span>
          {r.budget_micro !== null ? (
            <span className="tabular-mono">{referenceMoney(r.budget_micro, currency)}</span>
          ) : (
            <span>{t("portal.unlimited")}</span>
          )}
        </span>
      ),
    },
    {
      key: "status",
      header: t("common.status"),
      align: "right",
      cell: (r) => {
        const tone = r.status === "active" ? "healthy" : r.status === "disabled" ? "warning" : "neutral";
        return <StatusDot tone={tone} label={statusLabel(r.status, tx)} />;
      },
    },
    {
      key: "actions",
      header: tx("surface.colActions"),
      align: "right",
      hideable: false,
      cell: (r) => {
        if (r.status === "revoked") {
          return <span className="text-[12px] text-fg-3">--</span>;
        }
        const displayName = r.name || t("portal.untitled");
        const toggleLabel = `${r.status === "active" ? tx("surface.keyPause") : tx("surface.keyResume")} ${displayName}`;
        return (
          <div className="flex items-center justify-end gap-1">
            <Button
              size="icon"
              variant="ghost"
              disabled={togglingId === r.id}
              onClick={() => void handleToggleStatus(r)}
              aria-label={toggleLabel}
              title={toggleLabel}
              data-testid="portal-key-toggle"
            >
              {r.status === "active" ? (
                <Pause className="h-3.5 w-3.5 text-fg-2" />
              ) : (
                <Play className="h-3.5 w-3.5 text-fg-2" />
              )}
            </Button>
            <Button
              size="icon"
              variant="ghost"
              onClick={() => setEditingKey(r)}
              aria-label={`${t("common.edit")} ${displayName}`}
              data-testid="portal-edit-key-btn"
            >
              <Pencil className="h-3.5 w-3.5 text-fg-2" />
            </Button>
            <Button
              size="icon"
              variant="ghost"
              onClick={() => void handleRevoke(r.id)}
              aria-label={`${t("portal.revoke")} ${displayName}`}
            >
              <Trash2 className="h-3.5 w-3.5 text-negative-fg" />
            </Button>
          </div>
        );
      },
    },
  ];

  const activeCount = effectiveKeys.filter((k) => k.status === "active").length;

  return (
    <div className="space-y-4">
      <PageHeader
        title={t("portal.apiKeys")}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Badge className="text-[12px]">
              <span className="tabular-mono">{activeCount}</span> {t("portal.activeLabel")}
            </Badge>
            <Button
              type="button"
              variant="primary"
              onClick={() => {
                setErrorMsg("");
                setCreateOpen(true);
              }}
              data-testid="portal-open-create-key"
            >
              <Plus className="h-4 w-4" />
              <span>{t("portal.createKey")}</span>
            </Button>
          </div>
        }
      />

      {tableError ? (
        <div role="alert" className="rounded-md border border-negative/20 bg-negative-bg px-3.5 py-2.5 text-[14px] text-negative-fg">
          {tableError}
        </div>
      ) : null}

      <DataTable
        columns={columns}
        rows={effectiveKeys}
        rowKey={(r) => r.id}
        emptyMessage={t("portal.noKeysYet")}
        pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
      />

      {createOpen && !mintedSecret ? (
        <Drawer
          open
          width={560}
          onOpenChange={(open) => {
            if (!open && !busy) {
              setCreateOpen(false);
              setErrorMsg("");
            }
          }}
          title={t("portal.createKeyTitle")}
          footer={
            <>
              <Button
                variant="ghost"
                disabled={busy}
                onClick={() => {
                  setCreateOpen(false);
                  setErrorMsg("");
                }}
              >
                {t("common.cancel")}
              </Button>
              <Button
                type="submit"
                form="portal-create-key-form"
                variant="primary"
                disabled={busy}
                data-testid="portal-create-key-btn"
              >
                {busy ? t("portal.creatingKey") : t("portal.createKeySubmit")}
              </Button>
            </>
          }
        >
          <form id="portal-create-key-form" onSubmit={handleCreate} className="space-y-4">
            <Input
              id="portal-key-name"
              label={t("portal.keyName")}
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="prod-gateway"
              required
            />
            <ModelScopePicker
              id="portal-key-models"
              label={t("portal.keyModels")}
              models={modelOptions}
              value={allowedModels}
              onChange={setAllowedModels}
              disabled={busy}
            />
            <div className="space-y-1.5">
              <TextArea
                id="portal-key-allowed-ips"
                label={t("portal.keyAllowedIPs")}
                value={allowedIPs}
                onChange={(e) => setAllowedIPs(e.target.value)}
                placeholder={t("portal.keyAllowedIPsPlaceholder")}
                aria-describedby="portal-key-allowed-ips-hint"
                rows={3}
                className="tabular-mono"
              />
              <p id="portal-key-allowed-ips-hint" className="text-[13px] text-fg-2">
                {t("portal.keyAllowedIPsHint")}
              </p>
            </div>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <Input
                id="portal-key-budget"
                label={`${t("portal.keyBudgetCap")} (${currency || t("portal.credits")})`}
                type="number"
                step="0.01"
                min="0"
                value={budgetInput}
                onChange={(e) => setBudgetInput(e.target.value)}
                placeholder={t("portal.optionalCap")}
                className="tabular-mono"
              />
              <Input
                id="portal-key-rpm"
                label={t("portal.keyRpmCap")}
                type="number"
                min="1"
                value={rpmInput}
                onChange={(e) => setRpmInput(e.target.value)}
                placeholder={t("common.optional")}
                className="tabular-mono"
              />
            </div>
            {errorMsg ? (
              <div role="alert" className="rounded-md border border-negative/20 bg-negative-bg px-3.5 py-2.5 text-[14px] text-negative-fg">
                {errorMsg}
              </div>
            ) : null}
          </form>
        </Drawer>
      ) : null}

      {mintedSecret ? (
        <PortalMintedKeyDialog secret={mintedSecret} onClose={() => setMintedSecret(null)} />
      ) : null}

      {editingKey ? (
        <PortalEditKeyModal
          key={editingKey.id}
          keyItem={editingKey}
          models={models}
          currency={currency}
          onClose={() => setEditingKey(null)}
          onSaved={onReload}
        />
      ) : null}
    </div>
  );
}
