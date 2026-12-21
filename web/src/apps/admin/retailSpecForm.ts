import { formatMicroAmount } from "@/lib/api";
import type { AdminModel } from "./types";

export type RetailFormMode =
  | "per_token"
  | "per_call"
  | "per_second"
  | "per_image"
  | "per_1k_chars"
  | "items_advanced";

export type RetailSpecDimension = "resolution" | "image_size" | "quality" | "size";

export interface RetailSpecTier {
  value: string;
  price: string;
}

export interface RetailPricingForm {
  modality: string;
  mode: RetailFormMode;
  inputPrice: string;
  outputPrice: string;
  cacheReadPrice: string;
  cacheWritePrice: string;
  fixedPrice: string;
  unitPrice: string;
  tiered: boolean;
  specKey: RetailSpecDimension;
  tiers: RetailSpecTier[];
  isAdvanced: boolean;
  rawSpecJSON: string;
}

export interface SimpleRetailSpecs {
  meter: "output_video_ms" | "images" | "audio_ms" | "characters";
  basis: number;
  specKey: string;
  tiers: Array<{ value: string; priceMicro: number }>;
}

export interface SimpleRetailUnit {
  meter: "calls" | "output_video_ms" | "images" | "audio_ms" | "characters";
  basis: number;
  priceMicro: number;
}

const SCALE = 1_000_000n;
const MAX_MICRO = BigInt(Number.MAX_SAFE_INTEGER);
const SPEC_DIMS: readonly RetailSpecDimension[] = ["resolution", "image_size", "quality", "size"];

const isObject = (v: unknown): v is Record<string, unknown> =>
  v !== null && typeof v === "object" && !Array.isArray(v);
const isMicro = (v: unknown): v is number =>
  typeof v === "number" && Number.isSafeInteger(v) && v >= 0;
const onlyKeys = (obj: Record<string, unknown>, allowed: readonly string[]) =>
  Object.keys(obj).every((k) => allowed.includes(k));
const isSpecDim = (v: string): v is RetailSpecDimension =>
  (SPEC_DIMS as readonly string[]).includes(v);

export function toMicroDecimal(value: string): number | undefined {
  const match = /^(\d{0,16})(?:\.(\d{0,6}))?$/.exec(value.trim());
  if (!match || (!match[1] && !match[2])) return undefined;
  const result = BigInt(match[1]) * SCALE + BigInt((match[2] ?? "").padEnd(6, "0"));
  return result <= MAX_MICRO ? Number(result) : undefined;
}

export function fromMicroDecimal(value: number): string {
  const micro = BigInt(value);
  const fraction = String(micro % SCALE).padStart(6, "0").replace(/0+$/, "");
  return fraction ? `${micro / SCALE}.${fraction}` : String(micro / SCALE);
}

export function retailModesForModality(modality: string): readonly RetailFormMode[] {
  switch (modality) {
    case "video":
      return ["per_second", "per_call", "items_advanced"];
    case "image":
      return ["per_image", "per_call", "items_advanced"];
    case "audio":
      return ["per_second", "per_1k_chars", "per_call", "items_advanced"];
    case "rerank":
      return ["per_call", "per_token", "items_advanced"];
    default:
      return ["per_token", "per_call", "items_advanced"];
  }
}

export function defaultRetailMode(modality: string): RetailFormMode {
  return retailModesForModality(modality)[0];
}

export function defaultSpecKeyForModality(modality: string): RetailSpecDimension {
  if (modality === "video") return "resolution";
  if (modality === "image") return "image_size";
  return "quality";
}

export function retailMeterForMode(
  modality: string,
  mode: RetailFormMode,
): { meter: SimpleRetailSpecs["meter"]; basis: number } | null {
  if (mode === "per_second") {
    return modality === "audio"
      ? { meter: "audio_ms", basis: 1000 }
      : { meter: "output_video_ms", basis: 1000 };
  }
  if (mode === "per_image") return { meter: "images", basis: 1 };
  if (mode === "per_1k_chars") return { meter: "characters", basis: 1000 };
  return null;
}

function modeForSimpleMeter(
  meter: string,
  basis: number,
  modality: string,
): RetailFormMode | null {
  if (meter === "output_video_ms" && basis === 1000 && modality === "video") return "per_second";
  if (meter === "audio_ms" && basis === 1000 && modality === "audio") return "per_second";
  if (meter === "images" && basis === 1 && modality === "image") return "per_image";
  if (meter === "characters" && basis === 1000 && modality === "audio") return "per_1k_chars";
  return null;
}

function parseJSONObject(raw: string): Record<string, unknown> | undefined {
  try {
    const parsed: unknown = JSON.parse(raw);
    return isObject(parsed) ? parsed : undefined;
  } catch {
    return undefined;
  }
}

function parseSingleTierPrice(raw: unknown): number | undefined {
  if (!Array.isArray(raw) || raw.length !== 1) return undefined;
  const tier: unknown = raw[0];
  if (!isObject(tier) || !onlyKeys(tier, ["price_micro", "through"])) return undefined;
  if (!isMicro(tier.price_micro) || (tier.through !== undefined && tier.through !== 0)) return undefined;
  return tier.price_micro;
}

function isSimpleUnitMeter(
  meter: unknown,
  basis: unknown,
): meter is SimpleRetailSpecs["meter"] {
  if (meter === "images") return basis === 1;
  if (meter === "output_video_ms" || meter === "audio_ms" || meter === "characters") return basis === 1000;
  return false;
}

export function extractSimpleRetailSpecs(model: {
  billing_mode: string;
  retail_spec_json?: string;
}): SimpleRetailSpecs | null {
  if (model.billing_mode !== "items") return null;
  const book = parseJSONObject(model.retail_spec_json ?? "");
  if (!book || book.v !== 1 || !onlyKeys(book, ["v", "specs", "items"])) return null;
  if (!Array.isArray(book.specs) || book.specs.length === 0 || !Array.isArray(book.items)) return null;
  if (book.items.length !== book.specs.length) return null;

  let specKey = "";
  const specValues: string[] = [];
  for (const spec of book.specs) {
    if (!isObject(spec)) return null;
    const keys = Object.keys(spec);
    if (keys.length !== 1 || typeof spec[keys[0]] !== "string" || !spec[keys[0]]) return null;
    if (!specKey) specKey = keys[0];
    else if (keys[0] !== specKey) return null;
    specValues.push(spec[keys[0]] as string);
  }
  if (new Set(specValues).size !== specValues.length) return null;

  let meter: SimpleRetailSpecs["meter"] | "" = "";
  let basis = 0;
  const byValue = new Map<string, number>();
  for (const item of book.items) {
    if (!isObject(item) || !onlyKeys(item, ["meter", "basis", "when", "tiers"])) return null;
    if (!isSimpleUnitMeter(item.meter, item.basis)) return null;
    const price = parseSingleTierPrice(item.tiers);
    if (price === undefined || !isObject(item.when)) return null;
    const wKeys = Object.keys(item.when);
    if (wKeys.length !== 1 || wKeys[0] !== specKey || typeof item.when[specKey] !== "string") return null;
    const val = item.when[specKey] as string;
    if (!meter) {
      meter = item.meter;
      basis = item.basis as number;
    } else if (item.meter !== meter || item.basis !== basis) {
      return null;
    }
    if (byValue.has(val)) return null;
    byValue.set(val, price);
  }
  if (!meter || byValue.size !== specValues.length) return null;
  const tiers = specValues.map((value) => ({ value, priceMicro: byValue.get(value)! }));
  if (tiers.some((t) => t.priceMicro === undefined)) return null;
  return { meter, basis, specKey, tiers };
}

export function extractSimpleRetailUnit(model: {
  billing_mode: string;
  fixed_micro?: number;
  retail_spec_json?: string;
}): SimpleRetailUnit | null {
  if (model.billing_mode === "per_call") {
    return { meter: "calls", basis: 1, priceMicro: model.fixed_micro ?? 0 };
  }
  if (model.billing_mode !== "items") return null;
  const book = parseJSONObject(model.retail_spec_json ?? "");
  if (!book || book.v !== 1 || !onlyKeys(book, ["v", "items"]) || !Array.isArray(book.items) || book.items.length !== 1) {
    return null;
  }
  const item = book.items[0];
  if (!isObject(item) || !onlyKeys(item, ["meter", "basis", "tiers"])) return null;
  const price = parseSingleTierPrice(item.tiers);
  if (price === undefined) return null;
  if (item.meter === "calls" && item.basis === 1) {
    return { meter: "calls", basis: 1, priceMicro: price };
  }
  if (isSimpleUnitMeter(item.meter, item.basis)) {
    return { meter: item.meter, basis: item.basis as number, priceMicro: price };
  }
  return null;
}

export function defaultRetailPricingForm(modality: string): RetailPricingForm {
  const mode = defaultRetailMode(modality);
  const base: RetailPricingForm = {
    modality,
    mode,
    inputPrice: modality === "embedding" ? "1.2" : "10",
    outputPrice: modality === "embedding" ? "0" : "40",
    cacheReadPrice: "0",
    cacheWritePrice: "0",
    fixedPrice: modality === "rerank" ? "0.01" : "1",
    unitPrice: modality === "video" ? "0.5" : modality === "image" ? "0.3" : "0.05",
    tiered: false,
    specKey: defaultSpecKeyForModality(modality),
    tiers: [],
    isAdvanced: false,
    rawSpecJSON: "{}",
  };
  return { ...base, rawSpecJSON: buildRetailSpecJSON(base) || "{}" };
}

export function parseRetailPricingForm(
  model: AdminModel | null,
  fallbackModality = "llm",
): RetailPricingForm {
  if (!model) return defaultRetailPricingForm(fallbackModality);
  const base = defaultRetailPricingForm(model.modality);
  base.inputPrice = fromMicroDecimal(model.input_micro_per_1m ?? 0);
  base.outputPrice = fromMicroDecimal(model.output_micro_per_1m ?? 0);
  base.cacheReadPrice = fromMicroDecimal(model.cache_read_micro_per_1m ?? 0);
  base.cacheWritePrice = fromMicroDecimal(model.cache_write_micro_per_1m ?? 0);
  base.fixedPrice = fromMicroDecimal(model.fixed_micro ?? 0);
  base.rawSpecJSON = model.retail_spec_json || "{}";

  if (model.billing_mode === "per_call") {
    return { ...base, mode: "per_call", isAdvanced: false };
  }
  if (model.billing_mode !== "items") {
    return { ...base, mode: "per_token", isAdvanced: false };
  }

  const flat = extractSimpleRetailUnit(model);
  if (flat && flat.meter !== "calls") {
    const mode = modeForSimpleMeter(flat.meter, flat.basis, model.modality);
    if (mode) {
      return {
        ...base,
        mode,
        unitPrice: fromMicroDecimal(flat.priceMicro),
        tiered: false,
        isAdvanced: false,
      };
    }
  }

  const specs = extractSimpleRetailSpecs(model);
  if (specs && isSpecDim(specs.specKey)) {
    const mode = modeForSimpleMeter(specs.meter, specs.basis, model.modality);
    if (mode) {
      return {
        ...base,
        mode,
        tiered: true,
        specKey: specs.specKey,
        tiers: specs.tiers.map((t) => ({ value: t.value, price: fromMicroDecimal(t.priceMicro) })),
        isAdvanced: false,
      };
    }
  }

  return { ...base, mode: "items_advanced", isAdvanced: true };
}

export function parseRawRetailSpec(raw: string, current: RetailPricingForm): RetailPricingForm {
  const synthetic: AdminModel = {
    id: "",
    display_name: "",
    modality: current.modality,
    access_mode: "public",
    routing_strategy: "failover",
    sticky_enabled: false,
    sticky_ttl_sec: 0,
    billing_mode: "items",
    input_micro_per_1m: 0,
    output_micro_per_1m: 0,
    cache_read_micro_per_1m: 0,
    cache_write_micro_per_1m: 0,
    fixed_micro: 0,
    min_hold_micro: 0,
    retail_revision: 0,
    retail_spec_json: raw,
    sort_order: 0,
    visible_in_storefront: true,
    enabled: true,
  };
  const parsed = parseRetailPricingForm(synthetic, current.modality);
  return {
    ...current,
    mode: parsed.mode,
    unitPrice: parsed.mode === "items_advanced" ? current.unitPrice : parsed.unitPrice,
    tiered: parsed.tiered,
    specKey: parsed.specKey,
    tiers: parsed.tiers,
    isAdvanced: parsed.isAdvanced,
    rawSpecJSON: raw,
  };
}

export function buildRetailSpecJSON(form: RetailPricingForm): string {
  if (form.mode === "per_token" || form.mode === "per_call") return "{}";
  if (form.mode === "items_advanced" || form.isAdvanced) return form.rawSpecJSON.trim();
  const target = retailMeterForMode(form.modality, form.mode);
  if (!target) return "";
  if (!form.tiered) {
    const price = toMicroDecimal(form.unitPrice);
    if (price === undefined) return "";
    return JSON.stringify({
      v: 1,
      items: [{ meter: target.meter, basis: target.basis, tiers: [{ price_micro: price }] }],
    });
  }
  if (form.tiers.length === 0) return "";
  const seen = new Set<string>();
  const specs: Array<Record<string, string>> = [];
  const items: Array<Record<string, unknown>> = [];
  for (const row of form.tiers) {
    const val = row.value.trim();
    const price = toMicroDecimal(row.price);
    if (!val || price === undefined || seen.has(val)) return "";
    seen.add(val);
    specs.push({ [form.specKey]: val });
    items.push({
      meter: target.meter,
      basis: target.basis,
      when: { [form.specKey]: val },
      tiers: [{ price_micro: price }],
    });
  }
  return JSON.stringify({ v: 1, specs, items });
}

export interface RetailPayload {
  billing_mode: "per_token" | "per_call" | "items";
  input_micro_per_1m: number;
  output_micro_per_1m: number;
  cache_read_micro_per_1m: number;
  cache_write_micro_per_1m: number;
  fixed_micro: number;
  retail_spec_json: string;
}

export function buildRetailPayload(form: RetailPricingForm): RetailPayload | null {
  if (form.mode === "per_token") {
    const inp = toMicroDecimal(form.inputPrice);
    const out = form.modality === "embedding" ? 0 : toMicroDecimal(form.outputPrice);
    const cr = form.modality === "embedding" ? 0 : toMicroDecimal(form.cacheReadPrice || "0");
    const cw = form.modality === "embedding" ? 0 : toMicroDecimal(form.cacheWritePrice || "0");
    if (inp === undefined || out === undefined || cr === undefined || cw === undefined) return null;
    return {
      billing_mode: "per_token",
      input_micro_per_1m: inp,
      output_micro_per_1m: out,
      cache_read_micro_per_1m: cr,
      cache_write_micro_per_1m: cw,
      fixed_micro: 0,
      retail_spec_json: "{}",
    };
  }
  if (form.mode === "per_call") {
    const fixed = toMicroDecimal(form.fixedPrice);
    if (fixed === undefined) return null;
    return {
      billing_mode: "per_call",
      input_micro_per_1m: 0,
      output_micro_per_1m: 0,
      cache_read_micro_per_1m: 0,
      cache_write_micro_per_1m: 0,
      fixed_micro: fixed,
      retail_spec_json: "{}",
    };
  }
  const spec = buildRetailSpecJSON(form);
  if (!spec || spec === "{}") return null;
  return {
    billing_mode: "items",
    input_micro_per_1m: 0,
    output_micro_per_1m: 0,
    cache_read_micro_per_1m: 0,
    cache_write_micro_per_1m: 0,
    fixed_micro: 0,
    retail_spec_json: spec,
  };
}

export interface RetailSummaryLabels {
  perCall: string;
  perSecond: string;
  perImage: string;
  per1KChars: string;
  tierCountSuffix: string;
}

function unitTemplate(meter: string, labels: RetailSummaryLabels): string {
  switch (meter) {
    case "output_video_ms":
    case "audio_ms":
      return labels.perSecond;
    case "images":
      return labels.perImage;
    case "characters":
      return labels.per1KChars;
    default:
      return labels.perCall;
  }
}

export function formatRetailSpecSummary(
  retailSpecJSON: string,
  currency: string,
  labels: RetailSummaryLabels,
): { summary: string; tooltip?: string } | null {
  const flat = extractSimpleRetailUnit({ billing_mode: "items", retail_spec_json: retailSpecJSON });
  if (flat) {
    const amount = formatMicroAmount(flat.priceMicro, currency);
    return { summary: unitTemplate(flat.meter, labels).replace("{amount}", amount) };
  }
  const specs = extractSimpleRetailSpecs({ billing_mode: "items", retail_spec_json: retailSpecJSON });
  if (!specs) return null;
  const tmpl = unitTemplate(specs.meter, labels);
  const prices = specs.tiers.map((t) => t.priceMicro);
  const minP = Math.min(...prices);
  const maxP = Math.max(...prices);
  const amount =
    minP === maxP
      ? formatMicroAmount(minP, currency)
      : `${formatMicroAmount(minP, currency)}–${formatMicroAmount(maxP, currency)}`;
  const suffix = specs.tiers.length > 1
    ? labels.tierCountSuffix.replace("{count}", String(specs.tiers.length))
    : "";
  const tooltip = specs.tiers
    .map((t) => `${t.value} ${tmpl.replace("{amount}", formatMicroAmount(t.priceMicro, currency))}`)
    .join(" · ");
  return { summary: `${tmpl.replace("{amount}", amount)}${suffix}`, tooltip };
}
