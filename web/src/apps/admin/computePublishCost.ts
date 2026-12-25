import { COST_BASES } from "./costSpecForm";
import { fromMicroDecimal, toMicroDecimal } from "./retailSpecForm";
import type { PublishCurrency, PublishRetailItem } from "./types-compute";

interface CostTier { through?: number; amount: string }
interface CostItem {
  meter: string;
  basis: number;
  min?: number;
  max?: number;
  max_per_unit?: number;
  step?: number;
  incremental?: boolean;
  when?: Record<string, string>;
  tiers: CostTier[];
}

export interface PublishCostDraft {
  v: 1;
  currency: PublishCurrency;
  fixed_rate_ppm?: number;
  specs?: Record<string, string>[];
  items: CostItem[];
}

export function newPublishCost(
  currency: PublishCurrency,
  meter: keyof typeof COST_BASES,
  retailItems?: PublishRetailItem[],
  specs?: Record<string, string>[],
): PublishCostDraft {
  const items: CostItem[] = retailItems?.length
    ? retailItems.map((item) => ({
      meter: item.meter,
      basis: item.basis,
      when: item.when,
      tiers: [{ amount: "" }],
    }))
    : [{ meter, basis: COST_BASES[meter], tiers: [{ amount: "" }] }];
  return { v: 1, currency, specs, items };
}

// A parsed JSON number outside JS's safe integer range must stay in raw mode.
function safeIntegers(value: unknown): boolean {
  if (typeof value === "number") return Number.isSafeInteger(value);
  if (value && typeof value === "object") return Object.values(value).every(safeIntegers);
  return true;
}

export function readPublishCost(raw: string): PublishCostDraft | null {
  try {
    const cost = JSON.parse(raw);
    if (!cost || !safeIntegers(cost) || cost.v !== 1 || !["USD", "CNY"].includes(cost.currency) ||
      cost.bundle_points || cost.bundle_micro || cost.monthly_fee_micro ||
      !Array.isArray(cost.items) || !cost.items.length) return null;
    const items: CostItem[] = [];
    for (const item of cost.items) {
      if (typeof item?.meter !== "string" || !Number.isSafeInteger(item.basis) || item.basis <= 0 ||
        !Array.isArray(item.tiers) || !item.tiers.length) return null;
      const tiers: CostTier[] = [];
      for (const tier of item.tiers) {
        if (!Number.isSafeInteger(tier?.price_micro) || tier.price_micro < 0) return null;
        tiers.push({ through: tier.through, amount: fromMicroDecimal(tier.price_micro) });
      }
      items.push({ ...item, tiers });
    }
    return { ...cost, items };
  } catch {
    return null;
  }
}

export function encodePublishCost(draft: PublishCostDraft): string | null {
  const items = draft.items.map((item) => ({
    ...item,
    tiers: item.tiers.map(({ through, amount }) => ({ through, price_micro: toMicroDecimal(amount) })),
  }));
  if (!safeIntegers(items) || items.some((item) => item.tiers.some((tier) => tier.price_micro === undefined))) return null;
  return JSON.stringify({ ...draft, items });
}

export function formatPublishMicro(micro: string | bigint): string {
  const value = BigInt(micro);
  if (value <= BigInt(Number.MAX_SAFE_INTEGER)) return fromMicroDecimal(Number(value));
  const fraction = String(value % 1_000_000n).padStart(6, "0").replace(/0+$/, "");
  return String(value / 1_000_000n) + (fraction ? "." + fraction : "");
}

export function sixtySecondEstimate(draft: PublishCostDraft): string | null {
  const [item] = draft.items;
  if (draft.items.length !== 1 || item.meter !== "audio_ms" || item.basis !== 1000 ||
    item.when || item.min || item.max || item.step || item.max_per_unit || item.tiers.length !== 1) return null;
  const price = toMicroDecimal(item.tiers[0].amount);
  return price === undefined ? null : formatPublishMicro(BigInt(price) * 60n);
}

export function validRawPublishCost(raw: string): boolean {
  try {
    const cost = JSON.parse(raw);
    return cost?.v === 1 && (cost.currency === "USD" || cost.currency === "CNY") &&
      (Number.isInteger(cost.monthly_fee_micro) && cost.monthly_fee_micro > 0 ||
        Array.isArray(cost.items) && cost.items.length > 0);
  } catch {
    return false;
  }
}
