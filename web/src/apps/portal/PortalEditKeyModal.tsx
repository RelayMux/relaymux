import { type FormEvent, useMemo, useState } from "react";
import {
  Button,
  Input,
  Modal,
  ModelScopePicker,
  TextArea,
  useToast,
  type ModelScopeOption,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { ApiError, apiRequest } from "@/lib/api";
import { formatAllowedIPsInput, parseAllowedIPsInput } from "@/lib/ip-allowlist";
import type { PortalWorkspaceModel } from "./portal-workspace";
import type { PortalApiKey } from "./types";

function toLocalDateTimeInput(iso?: string | null): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function parseNullableInt(raw: string): number | null {
  const value = raw.trim();
  if (value === "") return null;
  const n = Number(value);
  return Number.isFinite(n) ? Math.trunc(n) : null;
}

export function PortalEditKeyModal({
  keyItem,
  models,
  currency,
  onClose,
  onSaved,
}: {
  keyItem: PortalApiKey;
  models: PortalWorkspaceModel[];
  currency: string;
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const { t } = useI18n();
  const { pushToast } = useToast();
  const [name, setName] = useState(keyItem.name);
  const [allowedModels, setAllowedModels] = useState<string[]>(
    keyItem.allowed_models.length > 0 ? keyItem.allowed_models : ["*"],
  );
  const [allowedIPs, setAllowedIPs] = useState(() => formatAllowedIPsInput(keyItem.allowed_ips));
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
  const [rpm, setRpm] = useState(keyItem.rpm_limit !== null ? String(keyItem.rpm_limit) : "");
  const [conc, setConc] = useState(
    keyItem.max_concurrency !== null ? String(keyItem.max_concurrency) : "",
  );
  const [budget, setBudget] = useState(
    keyItem.budget_micro !== null ? String(keyItem.budget_micro / 1_000_000) : "",
  );
  const [expires, setExpires] = useState(toLocalDateTimeInput(keyItem.expires_at));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError("");
    setBusy(true);
    try {
      const budgetMicro = budget.trim() !== "" ? Math.round(Number(budget) * 1_000_000) : null;
      const expiresDate = new Date(expires);
      const expiresAt =
        expires.trim() !== "" && !Number.isNaN(expiresDate.getTime())
          ? expiresDate.toISOString()
          : null;
      await apiRequest<PortalApiKey>(`/api/v1/portal/keys/${keyItem.id}`, {
        method: "PUT",
        body: {
          name: name.trim() || keyItem.name,
          allowed_models: allowedModels.length > 0 ? allowedModels : ["*"],
          allowed_ips: parseAllowedIPsInput(allowedIPs),
          rpm_limit: parseNullableInt(rpm),
          max_concurrency: parseNullableInt(conc),
          budget_micro: budgetMicro !== null && budgetMicro >= 0 ? budgetMicro : null,
          expires_at: expiresAt,
        },
      });
      pushToast({ title: t("portal.keyUpdatedToast"), tone: "healthy" });
      onClose();
      await onSaved();
    } catch (err) {
      if (err instanceof ApiError && err.status === 400 && err.message.includes("allowed_ips")) {
        setError(t("portal.keyAllowedIPsInvalid"));
      } else {
        setError(err instanceof ApiError ? err.message : t("portal.keyUpdateFailed"));
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t("portal.editKeyTitle")}
      description={t("portal.editKeySubtitle")}
      maxWidthClass="max-w-[580px]"
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button
            type="submit"
            form="portal-edit-key-form"
            variant="primary"
            disabled={busy}
            data-testid="portal-save-key-btn"
          >
            {busy ? t("common.loading") : t("common.saveChanges")}
          </Button>
        </>
      }
    >
      <form id="portal-edit-key-form" onSubmit={handleSubmit} className="space-y-4">
        <Input
          id="portal-edit-key-name"
          label={t("portal.keyName")}
          value={name}
          onChange={(e) => setName(e.target.value)}
          required
        />
        <ModelScopePicker
          id="portal-edit-key-models"
          label={t("portal.keyModels")}
          models={modelOptions}
          value={allowedModels}
          onChange={setAllowedModels}
          disabled={busy}
        />
        <div className="space-y-1.5">
          <TextArea
            id="portal-edit-key-allowed-ips"
            label={t("portal.keyAllowedIPs")}
            value={allowedIPs}
            onChange={(e) => setAllowedIPs(e.target.value)}
            placeholder={t("portal.keyAllowedIPsPlaceholder")}
            aria-describedby="portal-edit-key-allowed-ips-hint"
            rows={3}
            className="tabular-mono"
          />
          <p id="portal-edit-key-allowed-ips-hint" className="text-[13px] text-fg-2">
            {t("portal.keyAllowedIPsHint")}
          </p>
        </div>
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Input
            id="portal-edit-key-rpm"
            label={t("portal.keyRpmCap")}
            type="number"
            min="1"
            value={rpm}
            onChange={(e) => setRpm(e.target.value)}
            placeholder={t("common.optional")}
            className="tabular-mono"
          />
          <Input
            id="portal-edit-key-conc"
            label={t("portal.keyMaxConcurrency")}
            type="number"
            min="1"
            value={conc}
            onChange={(e) => setConc(e.target.value)}
            placeholder={t("common.optional")}
            className="tabular-mono"
          />
          <Input
            id="portal-edit-key-budget"
            label={`${t("portal.keyBudgetCap")} (${currency || t("portal.credits")})`}
            type="number"
            step="0.01"
            min="0"
            value={budget}
            onChange={(e) => setBudget(e.target.value)}
            placeholder={t("common.optional")}
            className="tabular-mono"
          />
          <Input
            id="portal-edit-key-expires"
            label={t("portal.keyExpiresAt")}
            type="datetime-local"
            value={expires}
            onChange={(e) => setExpires(e.target.value)}
            className="tabular-mono"
          />
        </div>
        {error ? (
          <div
            role="alert"
            className="rounded-md border border-negative/20 bg-negative-bg px-3.5 py-2.5 text-[14px] text-negative-fg"
          >
            {error}
          </div>
        ) : null}
      </form>
    </Modal>
  );
}
