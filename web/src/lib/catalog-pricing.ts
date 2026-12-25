import type { DisplayFX } from "./display-currency-context";

export type PriceUnit = "1m" | "1k";
type Integer = number | string;

export type PriceItem = {
  meter: string;
  basis: Integer;
  min?: Integer;
  max?: Integer;
  step?: Integer;
  max_per_unit?: Integer;
  incremental?: boolean;
  when?: Array<{ name: string; value: string }> | Record<string, string>;
  tiers: Array<{ through?: Integer; price_micro: Integer }>;
};

export type CatalogPricing = { currency: string; items: PriceItem[] };
export type OfficialPricing = CatalogPricing & { source_name: string; source_url?: string; updated_at: string };

export interface CatalogPriceModel {
  billing_mode: string;
  input_micro_per_1m: Integer;
  output_micro_per_1m: Integer;
  fixed_micro: Integer;
  cache_read_micro_per_1m?: Integer;
  cache_write_micro_per_1m?: Integer;
  retail_spec_json?: string;
  site_pricing?: CatalogPricing;
  official_reference?: OfficialPricing;
  exclusive_pricing?: CatalogPricing;
}

function integer(value: unknown): bigint | undefined {
  if (typeof value === "number" && Number.isSafeInteger(value)) return BigInt(value);
  if (typeof value === "string" && /^-?\d+$/.test(value)) return BigInt(value);
  return undefined;
}

// Multiply the exact rate by quantity/basis and the display FX ratio before formatting.
export function formatCatalogRate(micro: Integer, source: string, selected: string, fx?: DisplayFX,
  quantity = 1n, basis = 1n, minimumDigits = 2): string {
  const amount = integer(micro);
  if (amount === undefined || basis <= 0n || quantity <= 0n) return "—";
  const rate = integer(fx?.rate_ppm);
  const convert = source !== selected && (source === "USD" || source === "CNY") &&
    (selected === "USD" || selected === "CNY") && rate !== undefined && rate >= 4_000_000n && rate <= 10_000_000n;
  const scale = 1_000_000n;
  const numerator = (amount < 0n ? -amount : amount) * quantity * (convert ? source === "USD" ? rate : scale : 1n);
  const denominator = scale * basis * (convert ? source === "USD" ? scale : rate : 1n);
  const currency = convert ? selected : source;
  const symbol = currency === "USD" ? "$" : currency === "CNY" ? "¥" : "";
  const sign = amount < 0n ? "-" : "";

  let precision = Math.max(minimumDigits, convert ? 6 : 12);
  let base = 10n ** BigInt(precision);
  if ((numerator * base) % denominator !== 0n) {
    if (convert) {
      let firstSig = 0;
      for (let shifted = numerator; shifted < denominator; shifted *= 10n) firstSig += 1;
      const compactDigits = firstSig === 0 ? 2 : firstSig <= 2 ? 4 : firstSig + 2;
      precision = Math.max(minimumDigits, compactDigits);
      base = 10n ** BigInt(precision);
    } else {
      // Preserve finite same-currency rates even when the billing basis needs more decimal places.
      let otherFactors = denominator;
      while (otherFactors % 2n === 0n) otherFactors /= 2n;
      while (otherFactors % 5n === 0n) otherFactors /= 5n;
      const terminates = numerator % otherFactors === 0n;
      while (numerator * base < denominator || (terminates && (numerator * base) % denominator !== 0n)) {
        precision += 1;
        base *= 10n;
      }
    }
  }
  const scaled = numerator * base;
  const rounded = (scaled + denominator / 2n) / denominator;
  const fraction = (rounded % base).toString().padStart(precision, "0").replace(/0+$/, "").padEnd(minimumDigits, "0");
  const whole = (rounded / base).toLocaleString("en-US");
  return `${convert || scaled % denominator !== 0n ? "≈ " : ""}${sign}${symbol}${whole}${fraction ? `.${fraction}` : ""}`;
}

export function priceConditions(item: PriceItem) {
  const when = item.when ?? [];
  const entries = Array.isArray(when) ? when : Object.entries(when).map(([name, value]) => ({ name, value }));
  return [...entries].sort((a, b) => a.name.localeCompare(b.name));
}

function signature(item: PriceItem): string {
  return JSON.stringify([item.meter, String(item.basis), String(item.min ?? 0), String(item.max ?? 0),
    String(item.step ?? 0), String(item.max_per_unit ?? 0), Boolean(item.incremental),
    priceConditions(item).map(({ name, value }) => [name, value]), item.tiers.map((tier) => String(tier.through ?? 0))]);
}

function flat(meter: string, basis: number, price_micro: Integer): PriceItem {
  return { meter, basis, tiers: [{ price_micro }] };
}

function fallbackItems(model: CatalogPriceModel): PriceItem[] {
  if (model.billing_mode === "per_call") return [flat("calls", 1, model.fixed_micro)];
  if (model.billing_mode === "items") {
    try {
      const book = JSON.parse(model.retail_spec_json ?? "") as { items?: PriceItem[] } | null;
      return Array.isArray(book?.items) ? book.items.filter((item) => Array.isArray(item?.tiers) && typeof item.meter === "string") : [];
    } catch {
      return [];
    }
  }
  return [flat("input_tokens", 1_000_000, model.input_micro_per_1m), flat("output_tokens", 1_000_000, model.output_micro_per_1m)];
}

export function catalogPriceItems(model: CatalogPriceModel, currency: string) {
  const site = model.site_pricing ?? { currency, items: fallbackItems(model) };
  const ratesByItem = (pricing?: CatalogPricing) => new Map(pricing?.items.map((item) => [signature(item), { item, currency: pricing.currency }]));
  const exclusive = ratesByItem(model.exclusive_pricing);
  const official = ratesByItem(model.official_reference);
  return site.items.map((item) => {
    const key = signature(item);
    return { key, item, currency: site.currency, exclusive: exclusive.get(key), official: official.get(key) };
  });
}

export function isTokenMeter(meter: string) { return meter.endsWith("_tokens"); }

export function rateQuantity(meter: string, unit: PriceUnit): bigint {
  if (isTokenMeter(meter)) return unit === "1m" ? 1_000_000n : 1_000n;
  if (meter.endsWith("_ms") || meter === "characters") return 1_000n;
  return 1n;
}

export function priceBasis(item: PriceItem) { return integer(item.basis) ?? 0n; }
