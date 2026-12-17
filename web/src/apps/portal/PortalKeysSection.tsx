import { Check, Copy, Pause, Pencil, Play, Plus, Trash2 } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Panel,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { PortalEditKeyModal } from "./PortalEditKeyModal";
import { statusLabel, TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
import type { PortalApiKey, PortalKeyStatusResult } from "./types";

export function PortalKeysSection({
  keys,
  currency,
  onReload,
}: {
  keys: PortalApiKey[];
  currency: string;
  onReload: () => Promise<void>;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const [name, setName] = useState("");
  const [modelsRaw, setModelsRaw] = useState("*");
  const [budgetInput, setBudgetInput] = useState("");
  const [rpmInput, setRpmInput] = useState("");
  const [mintedSecret, setMintedSecret] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const [tableError, setTableError] = useState("");
  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [statusOverrides, setStatusOverrides] = useState<Record<string, string>>({});
  const [editingKey, setEditingKey] = useState<PortalApiKey | null>(null);
  const effectiveKeys = keys.map((key) =>
    statusOverrides[key.id] ? { ...key, status: statusOverrides[key.id] } : key,
  );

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
    setErrorMsg("");
    setBusy(true);
    try {
      const allowedModels = modelsRaw.split(",").map((s) => s.trim()).filter(Boolean);
      const budgetMicro = budgetInput.trim() !== "" ? Math.round(Number(budgetInput) * 1_000_000) : null;
      const rpmLimit = rpmInput.trim() !== "" ? Number(rpmInput) : null;
      const res = await apiRequest<{ key: PortalApiKey; secret: string }>("/api/v1/portal/keys", {
        method: "POST",
        body: {
          name: name.trim() || "default-key",
          allowed_models: allowedModels.length > 0 ? allowedModels : ["*"],
          rpm_limit: rpmLimit && rpmLimit > 0 ? rpmLimit : null,
          budget_micro: budgetMicro !== null && budgetMicro >= 0 ? budgetMicro : null,
        },
      });
      setMintedSecret(res.secret);
      setName("");
      setBudgetInput("");
      setRpmInput("");
      await onReload();
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : t("portal.keyCreateFailed"));
    } finally {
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

  async function copySecret() {
    if (!mintedSecret) return;
    try {
      await navigator.clipboard.writeText(mintedSecret);
    } catch {
      // Ignore clipboard failures in restricted browsers.
    }
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  }

  const columns: ColumnDef<PortalApiKey>[] = [
    {
      key: "name",
      header: t("portal.colName"),
      sortable: true,
      sortValue: (r) => r.name || t("portal.untitled"),
      cell: (r) => <span className="font-medium text-primary">{r.name || t("portal.untitled")}</span>,
    },
    {
      key: "prefix",
      header: t("portal.colKeyPrefix"),
      sortable: true,
      sortValue: (r) => r.key_prefix,
      cell: (r) => <span className="text-secondary tabular-mono">{r.key_prefix}...</span>,
    },
    {
      key: "scopes",
      header: t("portal.keyModels"),
      sortable: true,
      sortValue: (r) => r.allowed_models.join(", "),
      cell: (r) => <span className="text-[12px] text-secondary tabular-mono">{r.allowed_models.join(", ")}</span>,
    },
    {
      key: "budget",
      header: t("portal.colSpendCap"),
      sortable: true,
      sortValue: (r) => r.spent_micro,
      align: "right",
      cell: (r) => (
        <span className="whitespace-nowrap">
          <span className="tabular-mono">{formatMicroAmount(r.spent_micro, currency)}</span>
          <span className="text-tertiary"> / </span>
          {r.budget_micro !== null ? (
            <span className="tabular-mono">{formatMicroAmount(r.budget_micro, currency)}</span>
          ) : (
            <span>{t("portal.unlimited")}</span>
          )}
        </span>
      ),
    },
    {
      key: "status",
      header: t("common.status"),
      sortable: true,
      sortValue: (r) => statusLabel(r.status, tx),
      align: "right",
      cell: (r) => {
        const tone = r.status === "active" ? "healthy" : r.status === "disabled" ? "warning" : "neutral";
        return (
          <Badge tone={tone} className="text-[12px]">
            <StatusDot tone={tone} label={statusLabel(r.status, tx)} />
          </Badge>
        );
      },
    },
    {
      key: "actions",
      header: tx("surface.colActions"),
      align: "right",
      hideable: false,
      cell: (r) => {
        if (r.status === "revoked") {
          return <span className="text-[12px] text-tertiary">--</span>;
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
                <Pause className="h-3.5 w-3.5 text-secondary" />
              ) : (
                <Play className="h-3.5 w-3.5 text-secondary" />
              )}
            </Button>
            <Button
              size="icon"
              variant="ghost"
              onClick={() => setEditingKey(r)}
              aria-label={`${t("common.edit")} ${displayName}`}
              data-testid="portal-edit-key-btn"
            >
              <Pencil className="h-3.5 w-3.5 text-secondary" />
            </Button>
            <Button
              size="icon"
              variant="ghost"
              onClick={() => void handleRevoke(r.id)}
              aria-label={`${t("portal.revoke")} ${displayName}`}
            >
              <Trash2 className="h-3.5 w-3.5 text-danger" />
            </Button>
          </div>
        );
      },
    },
  ];

  const activeCount = effectiveKeys.filter((k) => k.status === "active").length;

  return (
    <div className="space-y-6">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-[24px] font-semibold tracking-[-0.02em] text-primary">{t("portal.apiKeys")}</h1>
        <Badge className="text-[12px]">
          {activeCount} {t("portal.activeLabel")}
        </Badge>
      </header>

      <Panel className="p-5">
        <h2 className="text-[16px] font-semibold text-primary">{t("portal.createKeyTitle")}</h2>
        <form onSubmit={handleCreate} className="mt-4 grid grid-cols-1 gap-4 md:grid-cols-4">
          <Input
            id="portal-key-name"
            label={t("portal.keyName")}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="prod-gateway"
            required
          />
          <Input
            id="portal-key-models"
            label={t("portal.keyModels")}
            value={modelsRaw}
            onChange={(e) => setModelsRaw(e.target.value)}
            placeholder={t("portal.keyModelsPlaceholder")}
            className="tabular-mono"
          />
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
          <div className="flex flex-wrap items-center justify-between gap-2 md:col-span-4">
            {errorMsg ? <span className="text-[14px] text-danger">{errorMsg}</span> : <span />}
            <Button type="submit" variant="primary" disabled={busy} data-testid="portal-create-key-btn">
              <Plus className="h-4 w-4" />
              <span>{busy ? t("portal.creatingKey") : t("portal.createKeySubmit")}</span>
            </Button>
          </div>
        </form>

        {mintedSecret ? (
          <div
            data-testid="minted-key-secret"
            className="mt-4 flex flex-wrap items-center justify-between gap-2 rounded-control border border-accent-border bg-accent-subtle px-3.5 py-3 text-[14px]"
          >
            <div className="min-w-0">
              <div className="font-medium text-primary">{t("portal.secretShownOnce")}</div>
              <code className="block truncate text-accent tabular-mono">{mintedSecret}</code>
            </div>
            <Button variant="secondary" onClick={() => void copySecret()}>
              {copied ? <Check className="h-3.5 w-3.5 text-healthy" /> : <Copy className="h-3.5 w-3.5" />}
              <span>{copied ? t("common.copied") : t("common.copy")}</span>
            </Button>
          </div>
        ) : null}
      </Panel>

      {tableError ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-bg px-3.5 py-2.5 text-[14px] text-danger">
          {tableError}
        </div>
      ) : null}

      <DataTable
        columns={columns}
        rows={effectiveKeys}
        rowKey={(r) => r.id}
        emptyMessage={t("portal.noKeysYet")}
        enableColumnToggle
        pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
      />

      {editingKey ? (
        <PortalEditKeyModal
          key={editingKey.id}
          keyItem={editingKey}
          currency={currency}
          onClose={() => setEditingKey(null)}
          onSaved={onReload}
        />
      ) : null}
    </div>
  );
}
