import { Check, Copy, Pencil, Plus, Trash2 } from "lucide-react";
import { type FormEvent, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Panel,
  PanelHeader,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { PortalEditKeyModal } from "./PortalEditKeyModal";
import type { PortalApiKey } from "./types";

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
  const [name, setName] = useState("");
  const [modelsRaw, setModelsRaw] = useState("*");
  const [budgetInput, setBudgetInput] = useState("");
  const [rpmInput, setRpmInput] = useState("");
  const [mintedSecret, setMintedSecret] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const [editingKey, setEditingKey] = useState<PortalApiKey | null>(null);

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
      setErrorMsg(err instanceof ApiError ? err.message : "Failed to create key");
    } finally {
      setBusy(false);
    }
  }

  async function handleRevoke(id: string) {
    setErrorMsg("");
    try {
      await apiRequest<{ ok: boolean }>(`/api/v1/portal/keys/${id}`, { method: "DELETE" });
      await onReload();
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : "Failed to revoke key");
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
      header: "Name",
      mono: true,
      cell: (r) => <span className="font-medium text-primary">{r.name || "Untitled"}</span>,
    },
    {
      key: "prefix",
      header: "Key Prefix",
      mono: true,
      cell: (r) => <span className="text-secondary">{r.key_prefix}...</span>,
    },
    {
      key: "scopes",
      header: "Allowed Models",
      mono: true,
      cell: (r) => <span className="text-[12px] text-secondary">{r.allowed_models.join(", ")}</span>,
    },
    {
      key: "budget",
      header: "Spend / Cap",
      mono: true,
      align: "right",
      cell: (r) =>
        r.budget_micro !== null
          ? `${formatMicroAmount(r.spent_micro, currency)} / ${formatMicroAmount(r.budget_micro, currency)}`
          : `${formatMicroAmount(r.spent_micro, currency)} / Unlimited`,
    },
    {
      key: "status",
      header: "Status",
      align: "right",
      cell: (r) => (
        <Badge tone={r.status === "active" ? "healthy" : "neutral"}>
          <StatusDot tone={r.status === "active" ? "healthy" : "neutral"} label={r.status} />
        </Badge>
      ),
    },
    {
      key: "actions",
      header: "",
      align: "right",
      cell: (r) =>
        r.status === "active" ? (
          <div className="flex items-center justify-end gap-1">
            <Button
              size="sm"
              variant="ghost"
              onClick={() => setEditingKey(r)}
              aria-label={`${t("common.edit")} ${r.name}`}
              data-testid="portal-edit-key-btn"
            >
              <Pencil className="h-3.5 w-3.5 text-secondary" />
            </Button>
            <Button
              size="sm"
              variant="ghost"
              onClick={() => handleRevoke(r.id)}
              aria-label={`Revoke ${r.name}`}
            >
              <Trash2 className="h-3.5 w-3.5 text-danger" />
            </Button>
          </div>
        ) : null,
    },
  ];

  return (
    <div className="space-y-5">
      <Panel className="p-5">
        <h2 className="text-[14px] font-medium text-primary">Create Virtual API Key</h2>
        <form onSubmit={handleCreate} className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-4">
          <Input
            id="portal-key-name"
            label="Key Name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="prod-gateway"
            required
          />
          <Input
            id="portal-key-models"
            label="Allowed Models"
            value={modelsRaw}
            onChange={(e) => setModelsRaw(e.target.value)}
            placeholder="* or model-a,model-b"
            className="tabular-mono"
          />
          <Input
            id="portal-key-budget"
            label={`Spending Cap (${currency || "Credits"})`}
            type="number"
            step="0.01"
            min="0"
            value={budgetInput}
            onChange={(e) => setBudgetInput(e.target.value)}
            placeholder="Optional cap"
            className="tabular-mono"
          />
          <Input
            id="portal-key-rpm"
            label="RPM Cap"
            type="number"
            min="1"
            value={rpmInput}
            onChange={(e) => setRpmInput(e.target.value)}
            placeholder="Optional"
            className="tabular-mono"
          />
          <div className="flex flex-wrap items-center justify-between gap-2 md:col-span-4">
            {errorMsg ? <span className="text-[12px] text-danger">{errorMsg}</span> : <span />}
            <Button type="submit" variant="primary" disabled={busy} data-testid="portal-create-key-btn">
              <Plus className="h-3.5 w-3.5" />
              <span>{busy ? "Creating..." : "Create API Key"}</span>
            </Button>
          </div>
        </form>

        {mintedSecret ? (
          <div
            data-testid="minted-key-secret"
            className="mt-4 flex flex-wrap items-center justify-between gap-2 rounded-control border border-accent-border bg-accent-subtle px-3 py-2.5 text-[12px]"
          >
            <div className="min-w-0">
              <div className="font-medium text-primary">Copy your new secret key (shown once):</div>
              <code className="block truncate text-accent tabular-mono">{mintedSecret}</code>
            </div>
            <Button size="sm" variant="secondary" onClick={copySecret}>
              {copied ? <Check className="h-3.5 w-3.5 text-healthy" /> : <Copy className="h-3.5 w-3.5" />}
              <span>{copied ? "Copied" : "Copy"}</span>
            </Button>
          </div>
        ) : null}
      </Panel>

      <Panel>
        <PanelHeader
          title={
            <div className="flex items-center gap-2">
              <span>API Keys</span>
              <Badge>{keys.filter((k) => k.status === "active").length} Active</Badge>
            </div>
          }
        />
        <div className="p-3">
          <DataTable
            columns={columns}
            rows={keys}
            rowKey={(r) => r.id}
            emptyMessage="No API keys created yet."
            className="border-0"
          />
        </div>
      </Panel>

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
