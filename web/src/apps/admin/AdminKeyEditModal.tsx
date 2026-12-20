import { type FormEvent, useState } from "react";
import { Button, Input, Modal, ModelScopePicker, TextArea } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { formatAllowedIPsInput, parseAllowedIPsInput } from "@/lib/ip-allowlist";
import { useCommerceText } from "./commerceI18n";
import type { AdminApiKey, AdminModel } from "./types";

function toLocalDateTime(iso?: string | null): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

export function AdminKeyEditModal({
  keyItem,
  models,
  currency,
  onClose,
  onSaved,
}: {
  keyItem: AdminApiKey;
  models: AdminModel[];
  currency: string;
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const ta = useCommerceText();
  const [name, setName] = useState(keyItem.name);
  const [allowedModels, setAllowedModels] = useState(keyItem.allowed_models.length ? keyItem.allowed_models : ["*"]);
  const [allowedIPs, setAllowedIPs] = useState(() => formatAllowedIPsInput(keyItem.allowed_ips));
  const [rpm, setRpm] = useState(String(keyItem.rpm_limit ?? ""));
  const [concurrency, setConcurrency] = useState(String(keyItem.max_concurrency ?? ""));
  const [budget, setBudget] = useState(keyItem.budget_micro === null ? "" : String(keyItem.budget_micro / 1_000_000));
  const initialExpiry = toLocalDateTime(keyItem.expires_at);
  const [expiry, setExpiry] = useState(initialExpiry);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (busy || keyItem.status === "revoked") return;
    setBusy(true);
    setError("");
    try {
      const expiresAt = expiry === initialExpiry ? keyItem.expires_at ?? null : expiry ? new Date(expiry).toISOString() : null;
      await apiRequest<AdminApiKey>(`/api/v1/admin/keys/${encodeURIComponent(keyItem.id)}`, {
        method: "PUT",
        body: {
          name: name.trim() || keyItem.name,
          allowed_models: allowedModels.length ? allowedModels : ["*"],
          allowed_ips: parseAllowedIPsInput(allowedIPs),
          rpm_limit: rpm === "" ? null : Number(rpm),
          max_concurrency: concurrency === "" ? null : Number(concurrency),
          budget_micro: budget === "" ? null : Math.round(Number(budget) * 1_000_000),
          expires_at: expiresAt,
        },
      });
      await onSaved();
    } catch (err) {
      if (err instanceof ApiError && err.status === 400 && err.message.includes("allowed_ips")) {
        setError(ta("commerceKeyAllowedIPsInvalid"));
      } else {
        setError(err instanceof ApiError ? err.message : ta("commerceKeyUpdateFailed"));
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
      title={ta("commerceKeyEditTitle")}
      maxWidthClass="max-w-[580px]"
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>{ta("cancel")}</Button>
          <Button type="submit" form="admin-edit-key-form" variant="primary" loading={busy} data-testid="admin-edit-key-submit">
            {ta("save")}
          </Button>
        </>
      }
    >
      <form id="admin-edit-key-form" onSubmit={handleSubmit} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Input
          id="admin-edit-key-name"
          label={ta("keyNameLabel")}
          value={name}
          onChange={(e) => setName(e.target.value)}
          containerClassName="sm:col-span-2"
          required
        />
        <ModelScopePicker
          id="admin-edit-key-models"
          label={ta("allowedModelsLabel")}
          models={models.map((m) => ({ id: m.id, displayName: m.display_name, modality: m.modality, accessMode: m.access_mode }))}
          value={allowedModels}
          onChange={setAllowedModels}
          disabled={busy}
          className="sm:col-span-2"
        />
        <div className="sm:col-span-2">
          <TextArea
            id="admin-edit-key-allowed-ips"
            label={ta("commerceKeyAllowedIPs")}
            value={allowedIPs}
            onChange={(e) => setAllowedIPs(e.target.value)}
            placeholder={ta("commerceKeyAllowedIPsPlaceholder")}
            aria-describedby="admin-edit-key-allowed-ips-hint"
            rows={3}
            className="tabular-mono"
          />
          <p id="admin-edit-key-allowed-ips-hint" className="mt-1.5 text-[13px] text-arco-text-2">
            {ta("commerceKeyAllowedIPsHint")}
          </p>
        </div>
        <Input
          id="admin-edit-key-rpm"
          label={ta("rpmLimitLabel")}
          type="number"
          min="0"
          value={rpm}
          onChange={(e) => setRpm(e.target.value)}
          placeholder={ta("optional")}
          className="tabular-mono"
        />
        <Input
          id="admin-edit-key-concurrency"
          label={ta("maxConcurrencyLabel")}
          type="number"
          min="0"
          value={concurrency}
          onChange={(e) => setConcurrency(e.target.value)}
          placeholder={ta("optional")}
          className="tabular-mono"
        />
        <Input
          id="admin-edit-key-budget"
          label={ta("budgetCapLabel").replace("{cur}", currency || ta("currencyBase"))}
          type="number"
          min="0"
          step="0.000001"
          value={budget}
          onChange={(e) => setBudget(e.target.value)}
          placeholder={ta("optional")}
          className="tabular-mono"
        />
        <Input
          id="admin-edit-key-expires"
          label={ta("expiresLabel")}
          type="datetime-local"
          value={expiry}
          onChange={(e) => setExpiry(e.target.value)}
          className="tabular-mono"
        />
        {error ? (
          <div role="alert" className="rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6 sm:col-span-2">
            {error}
          </div>
        ) : null}
      </form>
    </Modal>
  );
}
