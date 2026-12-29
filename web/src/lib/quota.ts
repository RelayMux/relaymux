export type PlanQuotaUnit = "money" | "tokens" | "requests";
export type PlanStackingMode = "queue" | "parallel";

export type ReferenceMoneyFn = (
  micro: number | string,
  baseCurrency: string,
  digits?: number,
) => string;

export function normalizeQuotaUnit(raw?: string | null): PlanQuotaUnit {
  if (raw === "tokens" || raw === "requests") {
    return raw;
  }
  return "money";
}

export function normalizeStackingMode(raw?: string | null): PlanStackingMode {
  return raw === "parallel" ? "parallel" : "queue";
}

export function formatQuotaAmount(
  value: number | null | undefined,
  unit: string | null | undefined,
  currency: string,
  referenceMoney: ReferenceMoneyFn,
  locale: string,
): string {
  if (value === null || value === undefined) return "--";
  const norm = normalizeQuotaUnit(unit);
  if (norm === "tokens") {
    return `${value.toLocaleString("en-US")} Tokens`;
  }
  if (norm === "requests") {
    const suffix = locale.startsWith("zh") ? "次" : "reqs";
    return `${value.toLocaleString("en-US")} ${suffix}`;
  }
  return referenceMoney(value, currency);
}

export function formatCompactTokenPreview(raw: string): string | null {
  const trimmed = raw.trim();
  if (!/^[0-9]+$/.test(trimmed)) return null;
  const n = Number(trimmed);
  if (!Number.isSafeInteger(n) || n <= 0) return null;
  const exact = n.toLocaleString("en-US");
  if (n >= 1_000_000) {
    const m = (n / 1_000_000).toFixed(n % 1_000_000 === 0 ? 0 : 2).replace(/\.?0+$/, "");
    return `${exact} Tokens (${m}M)`;
  }
  if (n >= 1_000) {
    const k = (n / 1_000).toFixed(n % 1_000 === 0 ? 0 : 1).replace(/\.?0+$/, "");
    return `${exact} Tokens (${k}K)`;
  }
  return `${exact} Tokens`;
}

export function formatPlanLimitsSummary(
  plan: {
    quota_unit?: string | null;
    quota_total?: number | null;
    quota_5h_micro?: number | null;
    quota_7d_micro?: number | null;
  },
  currency: string,
  referenceMoney: ReferenceMoneyFn,
  locale: string,
  labels: { total: string; h5: string; d7: string },
): string {
  const parts: string[] = [];
  if (plan.quota_total) {
    parts.push(`${labels.total} ${formatQuotaAmount(plan.quota_total, plan.quota_unit, currency, referenceMoney, locale)}`);
  }
  if (plan.quota_5h_micro) {
    parts.push(`${labels.h5} ${formatQuotaAmount(plan.quota_5h_micro, plan.quota_unit, currency, referenceMoney, locale)}`);
  }
  if (plan.quota_7d_micro) {
    parts.push(`${labels.d7} ${formatQuotaAmount(plan.quota_7d_micro, plan.quota_unit, currency, referenceMoney, locale)}`);
  }
  return parts.length ? parts.join(" · ") : "--";
}
