import { type FormEvent, useCallback, useEffect, useState } from "react";
import { Badge, Button, Drawer, Input, MetricStrip, SkeletonBar } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useReferenceMoney } from "@/lib/display-currency-context";
import { adminEnumLabel } from "./adminEnums";
import { useStableAdminText } from "./adminStableText";
import { UserDetailActivityLists } from "./UserDetailActivityLists";
import { UserTierSection } from "./UserTierSection";
import type { AdminAccessTier, AdminUserDetailResponse } from "./types";

export function UserDetailDrawer({
  userId,
  currentUserId,
  tiers,
  currency,
  onClose,
  onChanged,
}: {
  userId: string | null;
  currentUserId: string;
  tiers: AdminAccessTier[];
  currency: string;
  onClose: () => void;
  onChanged: () => Promise<void>;
}) {
  const ta = useStableAdminText();
  const referenceMoney = useReferenceMoney();
  const [detail, setDetail] = useState<AdminUserDetailResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [delta, setDelta] = useState("10");
  const [note, setNote] = useState(ta("detailDefaultNote"));

  const loadDetail = useCallback(async () => {
    if (!userId) {
      setDetail(null);
      setLoading(false);
      return;
    }
    setLoading(true);
    setErrMsg("");
    try {
      const res = await apiRequest<AdminUserDetailResponse>(
        `/api/v1/admin/users/${encodeURIComponent(userId)}`,
      );
      setDetail(res);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("userDetailLoadFailed"));
    } finally {
      setLoading(false);
    }
  }, [userId, ta]);

  useEffect(() => {
    setMsg("");
    setErrMsg("");
    void loadDetail();
  }, [loadDetail]);

  async function refreshAfterMutation() {
    await loadDetail();
    await onChanged();
  }

  async function handleToggleStatus() {
    if (!userId || !detail) return;
    setErrMsg("");
    setMsg("");
    setBusy(true);
    const next = detail.user.status === "active" ? "disabled" : "active";
    try {
      await apiRequest(`/api/v1/admin/users/${encodeURIComponent(userId)}/status`, {
        method: "PUT",
        body: { status: next },
      });
      setMsg(next === "disabled" ? ta("userDisabledMsg") : ta("userEnabledMsg"));
      await refreshAfterMutation();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("userStatusUpdateFailed"));
    } finally {
      setBusy(false);
    }
  }

  async function handleAdjust(e: FormEvent) {
    e.preventDefault();
    if (!userId) return;
    if (delta.trim() === "" || !Number.isFinite(Number(delta))) {
      setErrMsg(ta("balanceDeltaInvalid"));
      return;
    }
    setErrMsg("");
    setMsg("");
    setBusy(true);
    try {
      await apiRequest(`/api/v1/admin/users/${encodeURIComponent(userId)}/adjust`, {
        method: "POST",
        body: { delta_micro: Math.round(Number(delta) * 1_000_000), note: note.trim() || ta("detailDefaultNote") },
      });
      setMsg(ta("balanceAdjustedMsg"));
      await refreshAfterMutation();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("balanceAdjustFailed"));
    } finally {
      setBusy(false);
    }
  }

  const isSelf = Boolean(userId && userId === currentUserId);
  const tierKey = detail
    ? `${detail.user.id}:${detail.explicit_override?.tier_id ?? "none"}:${detail.explicit_override?.updated_at ?? "none"}:${detail.explicit_override?.rpm_limit_override ?? ""}:${detail.explicit_override?.max_concurrency_override ?? ""}:${detail.explicit_override?.max_async_tasks_override ?? ""}:${detail.explicit_override?.bypass_rate_limits ?? false}`
    : "none";

  return (
    <Drawer
      open={Boolean(userId)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={detail ? detail.user.email : ta("userDetailTitle")}
      subtitle={detail ? `${adminEnumLabel(ta, detail.user.role)} · ${detail.user.id}` : undefined}
    >
      {loading && !detail ? <SkeletonBar className="h-48 w-full" /> : null}
      {msg ? (
        <div
          role="status"
          aria-live="polite"
          className="rounded-md bg-positive-bg px-3 py-1.5 text-[12px] text-positive-fg"
        >
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div
          role="alert"
          className="mt-2 rounded-md bg-negative-bg px-3 py-1.5 text-[12px] text-negative-fg"
        >
          {errMsg}
        </div>
      ) : null}

      {detail ? (
        <div className="mt-4 space-y-5">
          <section className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-[14px] font-medium text-fg">{ta("accountStatusLabel")}</span>
              <Badge tone={detail.user.status === "active" ? "healthy" : "neutral"}>
                {adminEnumLabel(ta, detail.user.status)}
              </Badge>
              {isSelf ? (
                <span className="text-[12px] text-fg-2">{ta("currentSessionLocked")}</span>
              ) : null}
            </div>
            <Button
              size="sm"
              variant="secondary"
              disabled={busy || isSelf}
              onClick={() => void handleToggleStatus()}
            >
              {detail.user.status === "active" ? ta("disableUserBtn") : ta("enableUserBtn")}
            </Button>
          </section>

          <MetricStrip
            compact
            items={[
              { label: ta("balanceLabel"), value: referenceMoney(detail.balance.balance_micro, currency), tone: "accent" },
              { label: ta("heldLabel"), value: referenceMoney(detail.balance.held_micro, currency) },
              {
                label: ta("debtLabel"),
                value: referenceMoney(detail.balance.debt_micro, currency),
                tone: detail.balance.debt_micro > 0 ? "danger" : "default",
              },
            ]}
          />

          <UserTierSection
            key={tierKey}
            detail={detail}
            tiers={tiers}
            onChanged={refreshAfterMutation}
          />

          <section className="space-y-3 border-t border-border pt-4">
            <h3 className="text-[14px] font-semibold text-fg">{ta("balanceAdjustmentTitle")}</h3>
            <form onSubmit={handleAdjust} className="flex flex-wrap items-end gap-2">
              <Input
                id="user-balance-delta"
                label={ta("deltaLabel").replace("{cur}", currency || ta("currencyBase"))}
                value={delta}
                onChange={(e) => setDelta(e.target.value)}
                className="tabular-mono"
                containerClassName="w-32"
              />
              <Input
                id="user-balance-note"
                label={ta("noteLabel")}
                value={note}
                onChange={(e) => setNote(e.target.value)}
                containerClassName="min-w-[160px] flex-1"
              />
              <Button type="submit" size="sm" variant="secondary" disabled={busy}>
                {ta("adjustBalanceBtn")}
              </Button>
            </form>
          </section>

          <UserDetailActivityLists detail={detail} currency={currency} />
        </div>
      ) : null}
    </Drawer>
  );
}
