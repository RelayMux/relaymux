import { type FormEvent, useEffect, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import {
  formatCompactTokenPreview,
  normalizeQuotaUnit,
  normalizeStackingMode,
  type PlanQuotaUnit,
  type PlanStackingMode,
} from "@/lib/quota";
import { useCommerceText } from "./commerceI18n";
import { CurrencyConversionHint } from "./CurrencyConversionHint";
import type { AdminPlan } from "./types";

function defaultNewPlanValues(currency: string, unit: PlanQuotaUnit) {
  const isUSD = currency === "USD";
  if (unit === "tokens") {
    return { price: isUSD ? "4.9" : "19.9", total: "5000000", q5h: "", q7d: "" };
  }
  if (unit === "requests") {
    return { price: isUSD ? "9.9" : "29", total: "200", q5h: "", q7d: "" };
  }
  return isUSD
    ? { price: "9.9", total: "", q5h: "2", q7d: "15" }
    : { price: "29", total: "", q5h: "10", q7d: "80" };
}

function formatModelWeightsInput(weights?: Record<string, number>): string {
  if (!weights) return "";
  return Object.entries(weights)
    .map(([k, v]) => `${k}=${v}`)
    .join(", ");
}

function parseModelWeightsInput(raw: string): Record<string, number> | null {
  const trimmed = raw.trim();
  if (!trimmed) return {};
  const out: Record<string, number> = {};
  for (const part of trimmed.split(",")) {
    const item = part.trim();
    if (!item) continue;
    const sep = item.includes("=") ? "=" : ":";
    const idx = item.indexOf(sep);
    if (idx <= 0) return null;
    const key = item.slice(0, idx).trim();
    const valRaw = item.slice(idx + 1).trim();
    if (!key || !/^[0-9]+$/.test(valRaw)) return null;
    const num = Number(valRaw);
    if (!Number.isSafeInteger(num) || num < 1 || num > 10_000) return null;
    out[key] = num;
  }
  return out;
}

function parseQuotaInput(raw: string, unit: PlanQuotaUnit): number | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  const num = Number(trimmed);
  if (!Number.isFinite(num) || num <= 0) return null;
  return unit === "money" ? Math.round(num * 1_000_000) : Math.trunc(num);
}

function formatQuotaForInput(val: number | null | undefined, unit: PlanQuotaUnit): string {
  if (val == null || val <= 0) return "";
  return unit === "money" ? String(val / 1_000_000) : String(val);
}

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
  const curLabel = currency || ta("currencyBase");
  const [name, setName] = useState("");
  const [quotaUnit, setQuotaUnit] = useState<PlanQuotaUnit>("money");
  const [stackingMode, setStackingMode] = useState<PlanStackingMode>("queue");
  const [price, setPrice] = useState("9.9");
  const [days, setDays] = useState("30");
  const [quotaTotal, setQuotaTotal] = useState("");
  const [quota5h, setQuota5h] = useState("2");
  const [quota7d, setQuota7d] = useState("15");
  const [outputTokenWeight, setOutputTokenWeight] = useState("1");
  const [modelWeightsText, setModelWeightsText] = useState("");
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
      const unit = normalizeQuotaUnit(plan.quota_unit);
      setName(plan.name);
      setQuotaUnit(unit);
      setStackingMode(normalizeStackingMode(plan.stacking_mode));
      setPrice(String(plan.price_micro / 1_000_000));
      setDays(String(plan.duration_days));
      setQuotaTotal(formatQuotaForInput(plan.quota_total, unit));
      setQuota5h(formatQuotaForInput(plan.quota_5h_micro, unit));
      setQuota7d(formatQuotaForInput(plan.quota_7d_micro, unit));
      setOutputTokenWeight(String(plan.output_token_weight && plan.output_token_weight > 0 ? plan.output_token_weight : 1));
      setModelWeightsText(formatModelWeightsInput(plan.model_weights));
      setScope(plan.model_scope.join(","));
      setSortOrder(String(plan.sort_order ?? 0));
      setEnabled(plan.enabled);
    } else {
      const defaults = defaultNewPlanValues(currency, "money");
      setName("");
      setQuotaUnit("money");
      setStackingMode("queue");
      setPrice(defaults.price);
      setDays("30");
      setQuotaTotal(defaults.total);
      setQuota5h(defaults.q5h);
      setQuota7d(defaults.q7d);
      setOutputTokenWeight("1");
      setModelWeightsText("");
      setScope("*");
      setSortOrder("100");
      setEnabled(true);
    }
  }, [open, plan, currency]);

  function handleUnitChange(nextRaw: string) {
    const next = normalizeQuotaUnit(nextRaw);
    setQuotaUnit(next);
    if (!plan) {
      const defaults = defaultNewPlanValues(currency, next);
      setPrice(defaults.price);
      setQuotaTotal(defaults.total);
      setQuota5h(defaults.q5h);
      setQuota7d(defaults.q7d);
      if (next !== "money") {
        setStackingMode("parallel");
      } else {
        setStackingMode("queue");
      }
    }
    if (next !== "tokens") {
      setOutputTokenWeight("1");
    }
  }

  function handleOpenChange(next: boolean) {
    if (next || saving) return;
    setErrMsg("");
    onClose();
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (saving) return;
    setErrMsg("");

    const parsedWeights = parseModelWeightsInput(modelWeightsText);
    if (parsedWeights === null) {
      setErrMsg(ta("modelWeightsInvalid"));
      return;
    }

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
        quota_unit: quotaUnit,
        quota_total: parseQuotaInput(quotaTotal, quotaUnit),
        quota_5h_micro: parseQuotaInput(quota5h, quotaUnit),
        quota_7d_micro: parseQuotaInput(quota7d, quotaUnit),
        stacking_mode: stackingMode,
        model_scope: parsedScope.length ? parsedScope : ["*"],
        model_weights: Object.keys(parsedWeights).length ? parsedWeights : undefined,
        output_token_weight: quotaUnit === "tokens" ? Math.max(1, Math.trunc(Number(outputTokenWeight) || 1)) : 1,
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

  const totalLabel =
    quotaUnit === "tokens"
      ? ta("quotaTotalTokensLabel")
      : quotaUnit === "requests"
        ? ta("quotaTotalRequestsLabel")
        : ta("quotaTotalMoneyLabel").replace("{cur}", curLabel);
  const q5hLabel =
    quotaUnit === "tokens"
      ? ta("quota5hTokensLabel")
      : quotaUnit === "requests"
        ? ta("quota5hRequestsLabel")
        : ta("quota5hMoneyLabel").replace("{cur}", curLabel);
  const q7dLabel =
    quotaUnit === "tokens"
      ? ta("quota7dTokensLabel")
      : quotaUnit === "requests"
        ? ta("quota7dRequestsLabel")
        : ta("quota7dMoneyLabel").replace("{cur}", curLabel);

  return (
    <Drawer
      open={open}
      onOpenChange={handleOpenChange}
      title={title}
      subtitle={ta("planLedgerCurrencyBadge").replace("{cur}", curLabel)}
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
          className="mb-4 rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg"
        >
          {errMsg}
        </div>
      ) : null}
      <p className="mb-4 rounded-md border border-border bg-subtle px-3 py-2 text-[12px] text-fg-2">
        {ta("planLedgerCurrencyHint").replace("{cur}", curLabel)}
      </p>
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
        <Select
          id="plan-quota-unit"
          label={ta("planQuotaUnitLabel")}
          value={quotaUnit}
          onChange={handleUnitChange}
          disabled={saving}
        >
          <SelectOption value="money">{ta("planUnitMoney").replace("{cur}", curLabel)}</SelectOption>
          <SelectOption value="tokens">{ta("planUnitTokens")}</SelectOption>
          <SelectOption value="requests">{ta("planUnitRequests")}</SelectOption>
        </Select>
        <Select
          id="plan-stacking-mode"
          label={ta("planStackingModeLabel")}
          value={stackingMode}
          onChange={(v) => setStackingMode(normalizeStackingMode(v))}
          disabled={saving}
        >
          <SelectOption value="queue">{ta("planStackingQueue")}</SelectOption>
          <SelectOption value="parallel">{ta("planStackingParallel")}</SelectOption>
        </Select>
        <div className="space-y-1">
          <Input
            id="plan-price"
            label={ta("priceWithCurLabel").replace("{cur}", curLabel)}
            value={price}
            onChange={(e) => setPrice(e.target.value)}
            className="tabular-mono"
            required
            disabled={saving}
          />
          <CurrencyConversionHint decimal={price} baseCurrency={currency} testId="plan-price-conversion-hint" />
        </div>
        <Input
          id="plan-days"
          label={ta("durationDaysLabel")}
          type="number"
          min="1"
          max="3650"
          value={days}
          onChange={(e) => setDays(e.target.value)}
          className="tabular-mono"
          required
          disabled={saving}
        />
        <p className="m-0 text-[12px] text-fg-3 sm:col-span-2">{ta("quotaAtLeastOneHint")}</p>
        <div className="space-y-1 sm:col-span-2">
          <Input
            id="plan-quota-total"
            label={totalLabel}
            value={quotaTotal}
            onChange={(e) => setQuotaTotal(e.target.value)}
            className="tabular-mono"
            disabled={saving}
          />
          {quotaUnit === "money" ? (
            <CurrencyConversionHint decimal={quotaTotal} baseCurrency={currency} testId="plan-total-conversion-hint" />
          ) : quotaUnit === "tokens" && formatCompactTokenPreview(quotaTotal) ? (
            <span className="text-[11px] text-fg-3 tabular-mono">{formatCompactTokenPreview(quotaTotal)}</span>
          ) : null}
        </div>
        <div className="space-y-1">
          <Input
            id="plan-quota-5h"
            label={q5hLabel}
            value={quota5h}
            onChange={(e) => setQuota5h(e.target.value)}
            className="tabular-mono"
            disabled={saving}
          />
          {quotaUnit === "money" ? (
            <CurrencyConversionHint decimal={quota5h} baseCurrency={currency} testId="plan-5h-conversion-hint" />
          ) : quotaUnit === "tokens" && formatCompactTokenPreview(quota5h) ? (
            <span className="text-[11px] text-fg-3 tabular-mono">{formatCompactTokenPreview(quota5h)}</span>
          ) : null}
        </div>
        <div className="space-y-1">
          <Input
            id="plan-quota-7d"
            label={q7dLabel}
            value={quota7d}
            onChange={(e) => setQuota7d(e.target.value)}
            className="tabular-mono"
            disabled={saving}
          />
          {quotaUnit === "money" ? (
            <CurrencyConversionHint decimal={quota7d} baseCurrency={currency} testId="plan-7d-conversion-hint" />
          ) : quotaUnit === "tokens" && formatCompactTokenPreview(quota7d) ? (
            <span className="text-[11px] text-fg-3 tabular-mono">{formatCompactTokenPreview(quota7d)}</span>
          ) : null}
        </div>
        {quotaUnit === "tokens" ? (
          <Input
            id="plan-output-token-weight"
            label={ta("outputTokenWeightLabel")}
            type="number"
            min="1"
            max="100"
            value={outputTokenWeight}
            onChange={(e) => setOutputTokenWeight(e.target.value)}
            className="tabular-mono"
            disabled={saving}
            containerClassName="sm:col-span-2"
          />
        ) : null}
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
          id="plan-model-weights"
          label={ta("modelWeightsLabel")}
          value={modelWeightsText}
          onChange={(e) => setModelWeightsText(e.target.value)}
          placeholder={ta("modelWeightsPlaceholder")}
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
        <div className="flex items-end pb-1.5">
          <Checkbox checked={enabled} onChange={(e) => setEnabled(e.target.checked)} disabled={saving}>
            {ta("enabledLabel")}
          </Checkbox>
        </div>
      </form>
    </Drawer>
  );
}
