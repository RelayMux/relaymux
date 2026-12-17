import { type FormEvent, useCallback, useEffect, useState } from "react";
import { Badge, Button, Drawer, Input, MetricStrip, Panel, SkeletonBar } from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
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
  const [detail, setDetail] = useState<AdminUserDetailResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [delta, setDelta] = useState("10");
  const [note, setNote] = useState("admin console adjustment");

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
      setErrMsg(err instanceof ApiError ? err.message : "Failed to load user detail");
    } finally {
      setLoading(false);
    }
  }, [userId]);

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
      setMsg(next === "disabled" ? "User disabled and sessions revoked." : "User enabled.");
      await refreshAfterMutation();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to update user status");
    } finally {
      setBusy(false);
    }
  }

  async function handleAdjust(e: FormEvent) {
    e.preventDefault();
    if (!userId) return;
    if (delta.trim() === "" || !Number.isFinite(Number(delta))) {
      setErrMsg("Enter a numeric balance delta.");
      return;
    }
    setErrMsg("");
    setMsg("");
    setBusy(true);
    try {
      await apiRequest(`/api/v1/admin/users/${encodeURIComponent(userId)}/adjust`, {
        method: "POST",
        body: { delta_micro: Math.round(Number(delta) * 1_000_000), note: note.trim() || "admin adjustment" },
      });
      setMsg("User balance adjusted.");
      await refreshAfterMutation();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to adjust balance");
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
      title={detail ? detail.user.email : "User Detail"}
      subtitle={detail ? `${detail.user.role} · ${detail.user.id}` : undefined}
    >
      {loading && !detail ? <SkeletonBar className="h-48 w-full" /> : null}
      {msg ? (
        <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-1.5 text-[12px] text-healthy">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="mt-2 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}

      {detail ? (
        <div className="mt-3 space-y-4">
          <Panel className="flex flex-wrap items-center justify-between gap-2 p-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-[12px] font-medium text-primary">Account Status</span>
              <Badge tone={detail.user.status === "active" ? "healthy" : "neutral"}>
                {detail.user.status}
              </Badge>
              {isSelf ? (
                <span className="text-[11px] text-tertiary">Current session cannot be disabled.</span>
              ) : null}
            </div>
            <Button size="sm" variant="secondary" disabled={busy || isSelf} onClick={() => void handleToggleStatus()}>
              {detail.user.status === "active" ? "Disable User" : "Enable User"}
            </Button>
          </Panel>

          <MetricStrip
            compact
            items={[
              { label: "Balance", value: formatMicroAmount(detail.balance.balance_micro, currency), tone: "accent" },
              { label: "Held", value: formatMicroAmount(detail.balance.held_micro, currency) },
              {
                label: "Debt",
                value: formatMicroAmount(detail.balance.debt_micro, currency),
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

          <Panel className="p-3">
            <h3 className="mb-2 text-[12px] font-medium text-primary">Balance Adjustment</h3>
            <form onSubmit={handleAdjust} className="flex flex-wrap items-end gap-2">
              <Input
                label={`Delta (${currency || "Base"})`}
                value={delta}
                onChange={(e) => setDelta(e.target.value)}
                className="w-24 tabular-mono"
              />
              <Input
                label="Note"
                value={note}
                onChange={(e) => setNote(e.target.value)}
                containerClassName="min-w-[160px] flex-1"
              />
              <Button type="submit" size="sm" variant="secondary" disabled={busy}>
                Adjust Balance
              </Button>
            </form>
          </Panel>

          <UserDetailActivityLists detail={detail} currency={currency} />
        </div>
      ) : null}
    </Drawer>
  );
}
