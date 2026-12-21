import { formatMicroAmount } from "@/lib/api";

function asNumber(raw: unknown): number | null {
  if (typeof raw === "number" && Number.isFinite(raw)) return raw;
  if (typeof raw === "string" && raw.trim() !== "") {
    const n = Number(raw);
    return Number.isFinite(n) ? n : null;
  }
  return null;
}

function asRecord(raw: unknown): Record<string, unknown> | null {
  return raw && typeof raw === "object" && !Array.isArray(raw)
    ? (raw as Record<string, unknown>)
    : null;
}

function extractItems(root: unknown): Array<Record<string, unknown>> {
  if (Array.isArray(root)) {
    return root
      .map((entry) => asRecord(entry))
      .filter((entry): entry is Record<string, unknown> => entry !== null);
  }
  const rec = asRecord(root);
  if (!rec) return [];
  const items = rec.items;
  if (Array.isArray(items)) {
    return items
      .map((entry) => asRecord(entry))
      .filter((entry): entry is Record<string, unknown> => entry !== null);
  }
  const itemMap = asRecord(items);
  if (itemMap) {
    return Object.entries(itemMap).map(([meter, value]) => {
      const obj = asRecord(value);
      return obj ? { meter, ...obj } : { meter, price_micro: value };
    });
  }
  if (Array.isArray(rec.tiers) || rec.price_micro !== undefined || rec.price !== undefined) {
    return [rec];
  }
  return [];
}

function extractTierPrices(rawTiers: unknown): number[] {
  const list: unknown[] = Array.isArray(rawTiers)
    ? rawTiers
    : asRecord(rawTiers)
      ? Object.values(rawTiers as Record<string, unknown>)
      : rawTiers !== undefined
        ? [rawTiers]
        : [];
  const prices: number[] = [];
  for (const raw of list) {
    const direct = asNumber(raw);
    if (direct !== null) {
      prices.push(direct);
      continue;
    }
    const tier = asRecord(raw);
    if (!tier) continue;
    const price =
      asNumber(tier.price_micro) ?? asNumber(tier.price) ?? asNumber(tier.unit_micro);
    if (price !== null) prices.push(price);
  }
  return prices;
}

export interface RetailSpecBasisLabels {
  perCall: string;
  perUnit: string;
}

export type RetailSpecPriceFormatter = (micro: number, currency: string) => string;

/**
 * Safely parses retail_spec_json into readable itemized pricing lines.
 * Accepts item/tier arrays or maps and never throws on malformed input.
 */
export function parseRetailSpec(
  retailSpecJSON: string,
  currency: string,
  labels: RetailSpecBasisLabels,
  formatPrice: RetailSpecPriceFormatter = formatMicroAmount,
): string[] {
  if (!retailSpecJSON || !retailSpecJSON.trim()) return [];
  let root: unknown;
  try {
    root = JSON.parse(retailSpecJSON);
  } catch {
    return [];
  }
  const items = extractItems(root);
  const lines: string[] = [];
  for (const item of items) {
    const meter =
      typeof item.meter === "string" && item.meter.trim() ? item.meter.trim() : "usage";
    const basis = asNumber(item.basis) ?? 1;
    const when = asRecord(item.when);
    const whenPrefix = when
      ? Object.values(when)
        .filter((v): v is string => typeof v === "string" && v.trim() !== "")
        .join(" / ")
      : "";
    const friendlyUnit =
      (meter === "output_video_ms" || meter === "audio_ms") && basis === 1000
        ? "/ s"
        : meter === "images" && basis === 1
          ? "/ image"
          : meter === "characters" && basis === 1000
            ? "/ 1K chars"
            : null;
    const basisLabel =
      friendlyUnit ??
      (basis >= 1_000_000
        ? labels.perUnit.replace("{basis}", `${basis / 1_000_000}M`)
        : basis === 1
          ? labels.perCall
          : labels.perUnit.replace("{basis}", basis.toLocaleString("en-US")));
    const prices = extractTierPrices(item.tiers ?? item.price_micro ?? item.price);
    const prefix = whenPrefix ? `${whenPrefix} · ` : friendlyUnit ? "" : `${meter} `;
    if (prices.length === 0) {
      const direct = asNumber(item.amount_micro) ?? asNumber(item.unit_micro);
      if (direct === null) continue;
      lines.push(`${prefix}${formatPrice(direct, currency)} ${basisLabel}`);
      continue;
    }
    const formatted = prices.map((price) => formatPrice(price, currency)).join(" / ");
    lines.push(`${prefix}${formatted} ${basisLabel}`);
  }
  return lines;
}
