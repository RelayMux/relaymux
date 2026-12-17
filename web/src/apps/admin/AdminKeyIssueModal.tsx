import { KeyRound } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";
import { Button, Input, Modal } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { CommerceSelect } from "./CommerceSelect";
import { useCommerceText } from "./commerceI18n";
import type { AdminUser } from "./types";

export function AdminKeyIssueModal({
  open,
  users,
  currency,
  onClose,
  onIssued,
}: {
  open: boolean;
  users: AdminUser[];
  currency: string;
  onClose: () => void;
  onIssued: (secret: string, message: string) => Promise<void> | void;
}) {
  const ta = useCommerceText();
  const [userId, setUserId] = useState("");
  const [name, setName] = useState("");
  const [models, setModels] = useState("*");
  const [budget, setBudget] = useState("");
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    if (!open) return;
    setUserId(users[0]?.id ?? "");
    setName("");
    setModels("*");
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
      const allowed = models
        .split(",")
        .map((item) => item.trim())
        .filter(Boolean);
      const budgetMicro = budget.trim()
        ? Math.round(Number(budget) * 1_000_000)
        : null;
      const res = await apiRequest<{ secret: string }>("/api/v1/admin/keys", {
        method: "POST",
        body: {
          user_id: uid,
          name: name.trim() || ta("commerceKeyDefaultName"),
          allowed_models: allowed.length ? allowed : ["*"],
          budget_micro: budgetMicro,
        },
      });
      await onIssued(res.secret, ta("keyIssuedMsg"));
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("keyIssueFailed"));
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
          className="mb-4 rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger"
        >
          {errMsg}
        </div>
      ) : null}
      <form id="admin-key-form" onSubmit={handleSubmit} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <CommerceSelect
          id="admin-key-owner"
          label={ta("ownerLabel")}
          value={userId}
          onChange={(e) => setUserId(e.target.value)}
          disabled={users.length === 0}
        >
          {users.map((u) => (
            <option key={u.id} value={u.id}>
              {u.email}
            </option>
          ))}
        </CommerceSelect>
        <Input
          id="admin-key-name"
          label={ta("keyNameLabel")}
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder={ta("commerceKeyNamePlaceholder")}
          required
        />
        <Input
          id="admin-key-models"
          label={ta("allowedModelsLabel")}
          value={models}
          onChange={(e) => setModels(e.target.value)}
          placeholder={ta("commerceTierModelsPlaceholder")}
          className="tabular-mono"
          containerClassName="sm:col-span-2"
        />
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
