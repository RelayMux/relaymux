import { type FormEvent, useEffect, useState } from "react";
import { Button, Input, Modal } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { CommerceSelect } from "./CommerceSelect";
import { useCommerceText } from "./commerceI18n";
import type { AdminAccessTier, AdminUser } from "./types";

function parseNullableInt(raw: string): number | null {
  const value = raw.trim();
  if (value === "") return null;
  const n = Number(value);
  return Number.isFinite(n) ? Math.trunc(n) : null;
}

export function TierAssignModal({
  open,
  users,
  tiers,
  onClose,
  onSaved,
}: {
  open: boolean;
  users: AdminUser[];
  tiers: AdminAccessTier[];
  onClose: () => void;
  onSaved: (message: string) => Promise<void> | void;
}) {
  const ta = useCommerceText();
  const [userId, setUserId] = useState("");
  const [tierId, setTierId] = useState("");
  const [rpm, setRpm] = useState("");
  const [concurrency, setConcurrency] = useState("");
  const [asyncTasks, setAsyncTasks] = useState("");
  const [bypass, setBypass] = useState(false);
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    if (!open) return;
    setUserId(users[0]?.id ?? "");
    setTierId(tiers[0]?.id ?? "");
    setRpm("");
    setConcurrency("");
    setAsyncTasks("");
    setBypass(false);
    setErrMsg("");
    setBusy(false);
  }, [open, users, tiers]);

  function handleOpenChange(next: boolean) {
    if (next || busy) return;
    setErrMsg("");
    onClose();
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    const uid = userId || users[0]?.id;
    const tid = tierId || tiers[0]?.id;
    if (!uid || !tid) return;
    setErrMsg("");
    setBusy(true);
    try {
      await apiRequest(`/api/v1/admin/users/${uid}/tier`, {
        method: "PUT",
        body: {
          tier_id: tid,
          rpm_limit_override: parseNullableInt(rpm),
          max_concurrency_override: parseNullableInt(concurrency),
          max_async_tasks_override: parseNullableInt(asyncTasks),
          bypass_rate_limits: bypass,
        },
      });
      await onSaved(ta("tierOverrideAssignedMsg"));
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("tierAssignFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open={open}
      onOpenChange={handleOpenChange}
      title={ta("assignTierLabel")}
      description={ta("commerceTierAssignDesc")}
      maxWidthClass="max-w-[560px]"
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {ta("cancel")}
          </Button>
          <Button
            type="submit"
            form="tier-assign-form"
            variant="primary"
            loading={busy}
            disabled={!userId || !tierId}
          >
            {ta("applyUserTierBtn")}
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
      <form id="tier-assign-form" onSubmit={handleSubmit} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <CommerceSelect
          id="tier-assign-user"
          label={ta("userLabel")}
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
        <CommerceSelect
          id="tier-assign-tier"
          label={ta("accessTierLabel")}
          value={tierId}
          onChange={(e) => setTierId(e.target.value)}
          disabled={tiers.length === 0}
        >
          {tiers.map((t) => (
            <option key={t.id} value={t.id}>
              {t.name} ({t.slug})
            </option>
          ))}
        </CommerceSelect>
        <Input
          id="tier-assign-rpm"
          label={ta("overrideRpm")}
          type="number"
          min="1"
          value={rpm}
          onChange={(e) => setRpm(e.target.value)}
          placeholder={ta("overridePlaceholder")}
          className="tabular-mono"
        />
        <Input
          id="tier-assign-concurrency"
          label={ta("overrideConcurrency")}
          type="number"
          min="1"
          value={concurrency}
          onChange={(e) => setConcurrency(e.target.value)}
          placeholder={ta("overridePlaceholder")}
          className="tabular-mono"
        />
        <Input
          id="tier-assign-async"
          label={ta("overrideAsync")}
          type="number"
          min="1"
          value={asyncTasks}
          onChange={(e) => setAsyncTasks(e.target.value)}
          placeholder={ta("overridePlaceholder")}
          className="tabular-mono"
        />
        <label className="flex items-center gap-2 self-end pb-2 text-[14px] text-secondary">
          <input
            id="tier-assign-bypass"
            type="checkbox"
            checked={bypass}
            onChange={(e) => setBypass(e.target.checked)}
          />
          <span>{ta("commerceBypassRateLimits")}</span>
        </label>
      </form>
    </Modal>
  );
}
