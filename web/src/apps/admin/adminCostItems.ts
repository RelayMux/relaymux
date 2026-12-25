import { formatCatalogRate, isTokenMeter, priceBasis, rateQuantity, type PriceItem, type PriceUnit } from "@/lib/catalog-pricing";
import type { DisplayFX } from "@/lib/display-currency-context";
import type { AdminMessageKey } from "./i18n";
import type { AdminModel } from "./types";

const meters = {
  input_tokens: "modelPriceInput",
  output_tokens: "modelPriceOutput",
  cache_read_tokens: "modelPriceCacheRead",
  cache_write_tokens: "modelPriceCacheWrite",
  cache_write_5m_tokens: "modelPriceCacheWrite5m",
  cache_write_1h_tokens: "modelPriceCacheWrite1h",
  reasoning_tokens: "modelPriceReasoning",
  audio_ms: "modalityAudioLabel",
  input_video_ms: "modelPriceVideoInput",
  output_video_ms: "modelPriceVideoOutput",
  images: "modalityImageLabel",
  calls: "modelPriceCalls",
  characters: "modelPriceCharacters",
  searches: "modelPriceSearches",
  documents: "modelPriceDocuments",
  monthly: "modelPriceMonthly",
} satisfies Record<string, AdminMessageKey>;

export type AdminPriceText = (key: AdminMessageKey) => string;
export type AdminPriceBook = { currency: string; items: PriceItem[]; specs: Record<string, string>[] };
export type AdminCostBook = AdminPriceBook & { fixedRate?: string; bundle?: { points: string; micro: string } };
type BookJSON = { items?: PriceItem[]; specs?: Record<string, string>[] };

function exactInteger(value: unknown): value is string {
  return typeof value === "string" && /^\d+$/.test(value);
}

function readBook<T extends BookJSON>(raw: string | undefined): T | undefined {
  if (!raw) return undefined;
  try {
    // Keep int64 prices and thresholds exact across JSON.parse, leaving quoted text intact.
    return JSON.parse(raw.replace(/"(?:[^"\\]|\\.)*"|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g,
      (token) => /^-?\d+$/.test(token) ? `"${token}"` : token)) ?? undefined;
  } catch {
    return undefined;
  }
}

function bookItems(book: BookJSON | undefined): PriceItem[] {
  if (!Array.isArray(book?.items)) return [];
  return book.items.filter((item) => item && typeof item.meter === "string" && priceBasis(item) > 0n &&
    Array.isArray(item.tiers) && item.tiers.length > 0 && item.tiers.every((tier) => tier && exactInteger(tier.price_micro)));
}

function bookSpecs(book: BookJSON | undefined): Record<string, string>[] {
  return Array.isArray(book?.specs) ? book.specs : [];
}

function flat(meter: string, basis: number, price_micro: number | string): PriceItem {
  return { meter, basis, tiers: [{ price_micro }] };
}

export function adminRetailItems(model: AdminModel, currency: string): AdminPriceBook {
  if (model.billing_mode === "items") {
    const book = readBook(model.retail_spec_json);
    return { currency, items: bookItems(book), specs: bookSpecs(book) };
  }
  const items = model.billing_mode === "per_call" ? [flat("calls", 1, model.fixed_micro)] : [
    flat("input_tokens", 1_000_000, model.input_micro_per_1m),
    flat("output_tokens", 1_000_000, model.output_micro_per_1m),
    flat("cache_read_tokens", 1_000_000, model.cache_read_micro_per_1m),
    flat("cache_write_tokens", 1_000_000, model.cache_write_micro_per_1m),
  ].filter((item) => model.modality !== "embedding" || item.meter !== "output_tokens");
  return { currency, items, specs: [] };
}

export function parseAdminCost(raw: string | undefined): AdminCostBook {
  const book = readBook<BookJSON & {
    currency?: string; monthly_fee_micro?: string; fixed_rate_ppm?: string; bundle_points?: string; bundle_micro?: string;
  }>(raw);
  const currency = book?.currency === "USD" || book?.currency === "CNY" ? book.currency : "";
  if (!currency) return { currency, items: [], specs: [] };
  const items = bookItems(book);
  if (exactInteger(book?.monthly_fee_micro)) items.push(flat("monthly", 1, book.monthly_fee_micro));
  const bundle = exactInteger(book?.bundle_points) && exactInteger(book.bundle_micro) &&
    BigInt(book.bundle_points) > 0n && BigInt(book.bundle_micro) > 0n ? { points: book.bundle_points, micro: book.bundle_micro } : undefined;
  const fixedRate = exactInteger(book?.fixed_rate_ppm) && BigInt(book.fixed_rate_ppm) > 0n ? book.fixed_rate_ppm : undefined;
  return { currency, items, specs: bookSpecs(book), bundle, fixedRate };
}

export function priceMeters(...books: AdminPriceBook[]): string[] {
  const present = new Set(books.flatMap((book) => book.items.map((item) => item.meter)));
  return [...Object.keys(meters).filter((meter) => present.delete(meter)), ...present];
}

export function priceMeterLabel(meter: string, ta: AdminPriceText) {
  const key = meters[meter as keyof typeof meters];
  return key ? ta(key) : meter;
}

export function adminPriceUnit(meter: string, unit: PriceUnit, ta: AdminPriceText): string {
  if (isTokenMeter(meter)) return `/${ta(unit === "1m" ? "modelPricePer1M" : "modelPricePer1K")}`;
  if (meter.endsWith("_ms")) return `/${ta("modelPriceSecond")}`;
  switch (meter) {
    case "images": return `/${ta("modelPriceImageUnit")}`;
    case "calls": return `/${ta("modelPriceCallUnit")}`;
    case "characters": return `/${ta("modelPriceCharacterUnit")}`;
    case "monthly": return `/${ta("modelPriceMonthUnit")}`;
    case "searches": return `/${ta("modelPriceSearchUnit")}`;
    case "documents": return `/${ta("modelPriceDocumentUnit")}`;
    default: return `/${meter}`;
  }
}

export function formatAdminPrice(book: AdminCostBook, item: PriceItem, tier: PriceItem["tiers"][number],
  unit: PriceUnit, currency: string, fx?: DisplayFX): string {
  const bundle = item.meter === "monthly" ? undefined : book.bundle;
  const quantity = rateQuantity(item.meter, unit) * (bundle ? BigInt(bundle.micro) : 1n);
  const basis = priceBasis(item) * (bundle ? BigInt(bundle.points) * 1_000_000n : 1n);
  return formatCatalogRate(tier.price_micro, book.currency, currency, fx, quantity, basis,
    isTokenMeter(item.meter) && unit === "1k" ? 5 : 2);
}
