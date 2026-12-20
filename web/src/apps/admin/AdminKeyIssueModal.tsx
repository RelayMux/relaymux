import { KeyRound } from "lucide-react";
import { type FormEvent, useEffect, useMemo, useState } from "react";
import { Button, Input, Modal, ModelScopePicker, TextArea, type ModelScopeOption } from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { parseAllowedIPsInput } from "@/lib/ip-allowlist";
import { useCommerceText } from "./commerceI18n";
import type { AdminModel, AdminUser } from "./types";

export function AdminKeyIssueModal({
  open,
  users,
  models,
  currency,
  onClose,
  onIssued,
}: {
  open: boolean;
  users: AdminUser[];
  models: AdminModel[];
  currency: string;
  onClose: () => void;
  onIssued: (secret: string, message: string) => Promise<void> | void;
}) {
  const ta = useCommerceText();
  const [userId, setUserId] = useState("");
  const [name, setName] = useState("");
  const [allowedModels, setAllowedModels] = useState<string[]>(["*"]);
  const [allowedIPs, setAllowedIPs] = useState("");
  const [budget, setBudget] = useState("");
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState("");
  const modelOptions = useMemo<ModelScopeOption[]>(
    () =>
      models.map((m) => ({
        id: m.id,
        displayName: m.display_name,
        modality: m.modality,
        accessMode: m.access_mode,
      })),
    [models],
  );

  useEffect(() => {
    if (!open) return;
    setUserId(users[0]?.id ?? "");
    setName("");
    setAllowedModels(["*"]);
    setAllowedIPs("");
    setBudget("");
    setErrMsg("");
    setBusy(false);
  }, [open, users]);

  function handleOpenChange(next: boolean) {
    if (next || busy) return;
    setErrMsg("");
    onClose();
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    const uid = userId || users[0]?.id;
    if (!uid) return;
    setErrMsg("");
    setBusy(true);
    try {
      const budgetMicro = budget.trim()
        ? Math.round(Number(budget) * 1_000_000)
        : null;
      const res = await apiRequest<{ secret: string }>("/api/v1/admin/keys", {
        method: "POST",
        body: {
          user_id: uid,
          name: name.trim() || ta("commerceKeyDefaultName"),
          allowed_models: allowedModels.length ? allowedModels : ["*"],
          allowed_ips: parseAllowedIPsInput(allowedIPs),
          budget_micro: budgetMicro,
        },
      });
      await onIssued(res.secret, ta("keyIssuedMsg"));
    } catch (err) {
      if (err instanceof ApiError && err.status === 400 && err.message.includes("allowed_ips")) {
        setErrMsg(ta("commerceKeyAllowedIPsInvalid"));
      } else {
        setErrMsg(err instanceof ApiError ? err.message : ta("keyIssueFailed"));
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open={open}
      onOpenChange={handleOpenChange}
      title={ta("issueKeyBtn")}
      description={ta("commerceIssueKeyDesc")}
      maxWidthClass="max-w-[560px]"
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {ta("cancel")}
          </Button>
          <Button
            type="submit"
            form="admin-key-form"
            variant="primary"
            loading={busy}
            disabled={!userId}
            data-testid="admin-issue-key-submit"
          >
            <KeyRound className="h-3.5 w-3.5" />
            <span>{ta("issueKeyBtn")}</span>
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div
          role="alert"
          className="mb-4 rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6"
        >
          {errMsg}
        </div>
      ) : null}
      <form id="admin-key-form" onSubmit={handleSubmit} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Select
          id="admin-key-owner"
          label={ta("ownerLabel")}
          value={userId}
          onChange={setUserId}
          disabled={users.length === 0}
        >
          {users.map((u) => (
            <SelectOption key={u.id} value={u.id}>
              {u.email}
            </SelectOption>
          ))}
        </Select>
        <Input
          id="admin-key-name"
          label={ta("keyNameLabel")}
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder={ta("commerceKeyNamePlaceholder")}
          required
        />
        <ModelScopePicker
          id="admin-key-models"
          label={ta("allowedModelsLabel")}
          models={modelOptions}
          value={allowedModels}
          onChange={setAllowedModels}
          disabled={busy}
          className="sm:col-span-2"
        />
        <div className="sm:col-span-2">
          <TextArea
            id="admin-key-allowed-ips"
            label={ta("commerceKeyAllowedIPs")}
            value={allowedIPs}
            onChange={(e) => setAllowedIPs(e.target.value)}
            placeholder={ta("commerceKeyAllowedIPsPlaceholder")}
            aria-describedby="admin-key-allowed-ips-hint"
            rows={3}
            className="tabular-mono"
          />
          <p id="admin-key-allowed-ips-hint" className="mt-1.5 text-[13px] text-arco-text-2">
            {ta("commerceKeyAllowedIPsHint")}
          </p>
        </div>
        <Input
          id="admin-key-budget"
          label={ta("budgetCapLabel").replace("{cur}", currency || ta("currencyBase"))}
          type="number"
          step="0.01"
          min="0"
          value={budget}
          onChange={(e) => setBudget(e.target.value)}
          placeholder={ta("optional")}
          className="tabular-mono"
          containerClassName="sm:col-span-2"
        />
      </form>
    </Modal>
  );
}
