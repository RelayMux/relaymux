import { type FormEvent, useEffect, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useCommerceText } from "./commerceI18n";
import type { AdminPlan } from "./types";

export function BillingPlanDrawer({
  open,
  plan,
  currency,
  onClose,
  onSaved,
}: {
  open: boolean;
  plan: AdminPlan | null;
  currency: string;
  onClose: () => void;
  onSaved: (message: string) => Promise<void> | void;
}) {
  const ta = useCommerceText();
  const [name, setName] = useState("");
  const [price, setPrice] = useState("29");
  const [days, setDays] = useState("30");
  const [quota5h, setQuota5h] = useState("10");
  const [quota7d, setQuota7d] = useState("80");
  const [scope, setScope] = useState("*");
  const [sortOrder, setSortOrder] = useState("100");
  const [enabled, setEnabled] = useState(true);
  const [saving, setSaving] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    if (!open) return;
    setErrMsg("");
    setSaving(false);
    if (plan) {
      setName(plan.name);
      setPrice(String(plan.price_micro / 1_000_000));
      setDays(String(plan.duration_days));
      setQuota5h(plan.quota_5h_micro ? String(plan.quota_5h_micro / 1_000_000) : "");
      setQuota7d(plan.quota_7d_micro ? String(plan.quota_7d_micro / 1_000_000) : "");
      setScope(plan.model_scope.join(","));
      setSortOrder(String(plan.sort_order ?? 0));
      setEnabled(plan.enabled);
    } else {
      setName("");
      setPrice("29");
      setDays("30");
      setQuota5h("10");
      setQuota7d("80");
      setScope("*");
      setSortOrder("100");
      setEnabled(true);
    }
  }, [open, plan]);

  function handleOpenChange(next: boolean) {
    if (next || saving) return;
    setErrMsg("");
    onClose();
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (saving) return;
    setErrMsg("");
    setSaving(true);
    try {
      const parsedScope = scope
        .split(",")
        .map((item) => item.trim())
        .filter(Boolean);
      const body = {
        name: name.trim(),
        price_micro: Math.round(Number(price) * 1_000_000),
        duration_days: Number(days),
        quota_5h_micro: quota5h.trim() ? Math.round(Number(quota5h) * 1_000_000) : null,
        quota_7d_micro: quota7d.trim() ? Math.round(Number(quota7d) * 1_000_000) : null,
        model_scope: parsedScope.length ? parsedScope : ["*"],
        enabled,
        sort_order: Number(sortOrder || 0),
        ...(plan ? { revision: plan.revision } : {}),
      };
      let message: string;
      if (plan) {
        await apiRequest(`/api/v1/admin/plans/${plan.id}`, { method: "PUT", body });
        message = ta("planPublishedMsg")
          .replace("{name}", name.trim())
          .replace("{version}", String(plan.revision + 1));
      } else {
        await apiRequest("/api/v1/admin/plans", { method: "POST", body });
        message = ta("planCreatedMsg");
      }
      await onSaved(message);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("planSaveFailed"));
    } finally {
      setSaving(false);
    }
  }

  const title = plan
    ? ta("planUpdateTitle")
        .replace("{name}", plan.name)
        .replace("{version}", String(plan.revision + 1))
    : ta("planCreateTitle");

  return (
    <Drawer
      open={open}
      onOpenChange={handleOpenChange}
      title={title}
      subtitle={currency ? currency : undefined}
      footer={
        <>
          <Button variant="ghost" disabled={saving} onClick={onClose}>
            {ta("cancel")}
          </Button>
          <Button
            type="submit"
            form="billing-plan-form"
            variant="primary"
            loading={saving}
            data-testid="save-plan-btn"
          >
            {plan ? ta("publishRevisionBtn") : ta("createPlanBtn")}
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
      <form id="billing-plan-form" onSubmit={handleSubmit} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Input
          id="plan-name"
          label={ta("planNameLabel")}
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder={ta("planNamePlaceholder")}
          required
          disabled={saving}
          containerClassName="sm:col-span-2"
        />
        <Input
          id="plan-price"
          label={ta("priceWithCurLabel").replace("{cur}", currency || ta("currencyBase"))}
          value={price}
          onChange={(e) => setPrice(e.target.value)}
          className="tabular-mono"
          required
          disabled={saving}
        />
        <Input
          id="plan-days"
          label={ta("durationDaysLabel")}
          type="number"
          min="1"
          value={days}
          onChange={(e) => setDays(e.target.value)}
          className="tabular-mono"
          required
          disabled={saving}
        />
        <Input
          id="plan-quota-5h"
          label={ta("quota5hLabel")}
          value={quota5h}
          onChange={(e) => setQuota5h(e.target.value)}
          className="tabular-mono"
          disabled={saving}
        />
        <Input
          id="plan-quota-7d"
          label={ta("quota7dLabel")}
          value={quota7d}
          onChange={(e) => setQuota7d(e.target.value)}
          className="tabular-mono"
          disabled={saving}
        />
        <Input
          id="plan-scope"
          label={ta("modelScopeLabel")}
          value={scope}
          onChange={(e) => setScope(e.target.value)}
          placeholder={ta("modelScopePlaceholder")}
          className="tabular-mono"
          disabled={saving}
          containerClassName="sm:col-span-2"
        />
        <Input
          id="plan-sort"
          label={ta("sortOrder")}
          type="number"
          value={sortOrder}
          onChange={(e) => setSortOrder(e.target.value)}
          className="tabular-mono"
          disabled={saving}
        />
        <label className="flex items-center gap-2 self-end pb-2 text-[14px] text-secondary">
          <input
            id="plan-enabled"
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
            disabled={saving}
          />
          <span>{ta("enabledLabel")}</span>
        </label>
      </form>
    </Drawer>
  );
}
