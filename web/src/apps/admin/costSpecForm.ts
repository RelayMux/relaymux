import {
  extractSimpleRetailSpecs,
  extractSimpleRetailUnit,
  fromMicroDecimal,
  toMicroDecimal,
  type SimpleRetailSpecs,
} from "./retailSpecForm";

export const COST_BASES = {
  input_tokens: 1_000_000,
  output_tokens: 1_000_000,
  cache_read_tokens: 1_000_000,
  cache_write_tokens: 1_000_000,
  calls: 1,
  images: 1,
  output_video_ms: 1000,
  audio_ms: 1000,
  characters: 1000,
};

export type CostMeter = keyof typeof COST_BASES;
type Currency = "CNY" | "USD";
export type CostMode = "token" | "call" | "metered" | "monthly";

export interface CostSpecForm {
  modality: string;
  mode: CostMode;
  currency: Currency;
  prices: Partial<Record<CostMeter, string>>;
  maxPerUnit: Partial<Record<CostMeter, string>>;
  specPrices: Record<string, string>;
  specCaps: Record<string, string>;
  retailSpecs: SimpleRetailSpecs | null;
  monthlyFee: string;
  isAdvanced: boolean;
  raw: string;
}

export interface RetailModelLike {
  modality: string;
  billing_mode: string;
  fixed_micro?: number;
  input_micro_per_1m?: number;
  output_micro_per_1m?: number;
  cache_read_micro_per_1m?: number;
  cache_write_micro_per_1m?: number;
  retail_spec_json?: string;
}

const MODALITY_METERS: Record<string, readonly CostMeter[]> = {
  llm: ["input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens"],
  embedding: ["input_tokens"],
  rerank: ["calls"],
  image: ["calls", "images"],
  video: ["output_video_ms", "calls"],
  audio: ["audio_ms", "characters", "calls"],
};

const CROSS_TOKEN_METERS: readonly CostMeter[] = ["output_tokens", "input_tokens"];

export const CROSS_TOKEN_CAP_PRESETS: Record<string, ReadonlyArray<{ label: string; cap: string; spec?: string }>> = {
  video: [
    { label: "480p (10,000/s)", cap: "10000", spec: "480p" },
    { label: "720p (22,000/s)", cap: "22000", spec: "720p" },
    { label: "1080p (50,000/s)", cap: "50000", spec: "1080p" },
  ],
  image: [
    { label: "1K (1,200)", cap: "1200", spec: "1K" },
    { label: "2K (1,800)", cap: "1800", spec: "2K" },
    { label: "4K (4,000)", cap: "4000", spec: "4K" },
  ],
};

export function costModes(modality: string): readonly CostMode[] {
  if (modality === "llm") return ["token", "call", "monthly"];
  if (modality === "embedding") return ["token", "call"];
  if (modality === "video" || modality === "image" || modality === "audio") {
    return ["metered", "token", "monthly"];
  }
  return ["metered", "monthly"];
}

export function costMeters(modality: string, mode: CostMode): readonly CostMeter[] {
  if (mode === "monthly") return [];
  if (mode === "call") return ["calls"];
  if (mode === "token" && (modality === "video" || modality === "image" || modality === "audio")) {
    return CROSS_TOKEN_METERS;
  }
  return MODALITY_METERS[modality] ?? ["calls"];
}

export function isCrossMeterTokenMode(model: RetailModelLike, mode: CostMode): boolean {
  return mode === "token" && model.billing_mode !== "per_token";
}

const SCALE = 1_000_000n;
const MAX_MICRO = BigInt(Number.MAX_SAFE_INTEGER);
const isCurrency = (v: unknown): v is Currency => v === "USD" || v === "CNY";
const isMicro = (v: unknown): v is number => typeof v === "number" && Number.isSafeInteger(v) && v >= 0;
const isPosInt = (v: unknown): v is number => typeof v === "number" && Number.isSafeInteger(v) && v > 0;
const isMeter = (v: unknown): v is CostMeter => typeof v === "string" && Object.hasOwn(COST_BASES, v);

function toPositiveInt(value: string): number | undefined {
  const s = value.trim();
  if (!/^\d{1,12}$/.test(s)) return undefined;
  const n = Number(s);
  return Number.isSafeInteger(n) && n > 0 ? n : undefined;
}

function parseObject(raw: string): Record<string, unknown> | undefined {
  try {
    const value: unknown = JSON.parse(raw);
    return isObject(value) ? value : undefined;
  } catch {
    return undefined;
  }
}

function isObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function onlyKeys(value: Record<string, unknown>, keys: readonly string[]): boolean {
  return Object.keys(value).every((key) => keys.includes(key));
}

type FlatItem = {
  meter: string;
  basis: number;
  price: number;
  max?: number;
  maxPerUnit?: number;
  when?: Record<string, string>;
};

function parseItem(entry: unknown, allowWhen: boolean): FlatItem | undefined {
  const allowedKeys = allowWhen
    ? ["meter", "basis", "tiers", "max", "max_per_unit", "when"]
    : ["meter", "basis", "tiers", "max", "max_per_unit"];
  if (!isObject(entry) || !onlyKeys(entry, allowedKeys) ||
    typeof entry.meter !== "string" || !isMicro(entry.basis) || entry.basis === 0 ||
    !Array.isArray(entry.tiers) || entry.tiers.length !== 1) return undefined;
  const tier: unknown = entry.tiers[0];
  if (!isObject(tier) || !onlyKeys(tier, ["price_micro", "through"]) ||
    !isMicro(tier.price_micro) || (tier.through !== undefined && tier.through !== 0)) return undefined;
  if (entry.max !== undefined && !isMicro(entry.max)) return undefined;
  if (entry.max_per_unit !== undefined && !isMicro(entry.max_per_unit)) return undefined;
  let when: Record<string, string> | undefined;
  if (entry.when !== undefined) {
    if (!allowWhen || !isObject(entry.when)) return undefined;
    when = {};
    for (const [k, v] of Object.entries(entry.when)) {
      if (typeof v !== "string" || !v) return undefined;
      when[k] = v;
    }
  }
  return {
    meter: entry.meter,
    basis: entry.basis,
    price: tier.price_micro,
    max: entry.max || undefined,
    maxPerUnit: entry.max_per_unit || undefined,
    when,
  };
}

function flatItems(value: unknown): FlatItem[] | undefined {
  if (!Array.isArray(value) || value.length === 0 || value.length > 64) return undefined;
  const items: FlatItem[] = [];
  const meters = new Set<string>();
  for (const entry of value) {
    const parsed = parseItem(entry, false);
    if (!parsed || meters.has(parsed.meter)) return undefined;
    meters.add(parsed.meter);
    items.push(parsed);
  }
  return items;
}

function parseMatchingSpecCost(
  data: Record<string, unknown>,
  retailSpecs: SimpleRetailSpecs,
  baseForm: CostSpecForm,
): CostSpecForm | null {
  if (!Array.isArray(data.specs) || !Array.isArray(data.items) ||
    data.specs.length !== retailSpecs.tiers.length || data.items.length !== retailSpecs.tiers.length) {
    return null;
  }
  const wantValues = new Set(retailSpecs.tiers.map((t) => t.value));
  const gotSpecValues = new Set<string>();
  for (const spec of data.specs) {
    if (!isObject(spec)) return null;
    const keys = Object.keys(spec);
    if (keys.length !== 1 || keys[0] !== retailSpecs.specKey) return null;
    const val = spec[retailSpecs.specKey];
    if (typeof val !== "string" || !wantValues.has(val) || gotSpecValues.has(val)) return null;
    gotSpecValues.add(val);
  }
  const parsedItems: FlatItem[] = [];
  for (const rawItem of data.items) {
    const item = parseItem(rawItem, true);
    if (!item || !item.when) return null;
    const wKeys = Object.keys(item.when);
    if (wKeys.length !== 1 || wKeys[0] !== retailSpecs.specKey || !wantValues.has(item.when[retailSpecs.specKey])) {
      return null;
    }
    parsedItems.push(item);
  }
  if (parsedItems.every((i) => i.meter === retailSpecs.meter && i.basis === retailSpecs.basis && !i.max && !i.maxPerUnit)) {
    const specPrices: Record<string, string> = {};
    for (const item of parsedItems) {
      specPrices[item.when![retailSpecs.specKey]] = fromMicroDecimal(item.price);
    }
    return { ...baseForm, mode: "metered", specPrices };
  }
  if (parsedItems.every((i) => i.meter === "output_tokens" && i.basis === 1_000_000 && !i.max && isPosInt(i.maxPerUnit))) {
    const firstPrice = parsedItems[0].price;
    if (!parsedItems.every((i) => i.price === firstPrice)) return null;
    const specCaps: Record<string, string> = {};
    for (const item of parsedItems) {
      specCaps[item.when![retailSpecs.specKey]] = String(item.maxPerUnit);
    }
    return {
      ...baseForm,
      mode: "token",
      prices: { output_tokens: fromMicroDecimal(firstPrice) },
      specCaps,
    };
  }
  return null;
}

export function parseCostSpecJSON(
  raw: string,
  modality: string,
  defaultCurrency = "CNY",
  retailModel?: RetailModelLike,
): CostSpecForm {
  const modes = costModes(modality);
  const retailSpecs = retailModel ? extractSimpleRetailSpecs(retailModel) : null;
  const data = parseObject(raw);
  const form: CostSpecForm = {
    modality,
    mode: modes[0],
    currency: isCurrency(defaultCurrency) ? defaultCurrency : "CNY",
    prices: {},
    maxPerUnit: {},
    specPrices: {},
    specCaps: {},
    retailSpecs,
    monthlyFee: "",
    isAdvanced: false,
    raw,
  };
  if (!raw.trim() || (data && Object.keys(data).length === 0)) return form;

  const advanced = { ...form, isAdvanced: true };
  if (!data || data.v !== 1 || !isCurrency(data.currency)) return advanced;
  form.currency = data.currency;

  if (onlyKeys(data, ["v", "currency", "specs", "items"]) && data.specs !== undefined) {
    if (!retailSpecs) return advanced;
    return parseMatchingSpecCost(data, retailSpecs, form) ?? advanced;
  }

  if (!onlyKeys(data, ["v", "currency", "items", "monthly_fee_micro"])) return advanced;
  if (isMicro(data.monthly_fee_micro) && data.monthly_fee_micro > 0) {
    if (!modes.includes("monthly") || (data.items != null && (!Array.isArray(data.items) || data.items.length !== 0))) return advanced;
    return { ...form, mode: "monthly", monthlyFee: fromMicroDecimal(data.monthly_fee_micro) };
  }
  if (data.monthly_fee_micro !== undefined && data.monthly_fee_micro !== 0) return advanced;
  const items = flatItems(data.items);
  if (!items) return advanced;

  let mode: CostMode = form.mode;
  if (modes.includes("call") && items.length === 1 && items[0].meter === "calls") {
    mode = "call";
  } else if (modes.includes("token") && items.every((i) => i.meter === "input_tokens" || i.meter === "output_tokens" || i.meter === "cache_read_tokens" || i.meter === "cache_write_tokens")) {
    mode = "token";
  }
  const allowed = costMeters(modality, mode);
  for (const item of items) {
    if (!isMeter(item.meter) || !allowed.includes(item.meter) || COST_BASES[item.meter] !== item.basis) return advanced;
    if (item.max && mode !== "token" && !(retailModel?.billing_mode === "per_call")) return advanced;
    form.prices[item.meter] = fromMicroDecimal(item.price);
    const cap = item.maxPerUnit ?? item.max;
    if (cap) form.maxPerUnit[item.meter] = String(cap);
  }
  return { ...form, mode };
}

export function buildCostSpecJSON(state: CostSpecForm, retailModel?: RetailModelLike): string {
  if (state.isAdvanced) return state.raw;
  const header = { v: 1, currency: state.currency };
  if (state.mode === "monthly") {
    const fee = toMicroDecimal(state.monthlyFee);
    return fee ? JSON.stringify({ ...header, monthly_fee_micro: fee }) : "";
  }
  if (state.retailSpecs && state.mode === "metered") {
    const specs: Array<Record<string, string>> = [];
    const items: Array<Record<string, unknown>> = [];
    for (const tier of state.retailSpecs.tiers) {
      const price = toMicroDecimal(state.specPrices[tier.value] ?? "");
      if (price === undefined) return "";
      specs.push({ [state.retailSpecs.specKey]: tier.value });
      items.push({
        meter: state.retailSpecs.meter,
        basis: state.retailSpecs.basis,
        when: { [state.retailSpecs.specKey]: tier.value },
        tiers: [{ price_micro: price }],
      });
    }
    return JSON.stringify({ ...header, specs, items });
  }
  if (state.retailSpecs && state.mode === "token") {
    const price = toMicroDecimal(state.prices.output_tokens ?? "");
    if (price === undefined) return "";
    const specs: Array<Record<string, string>> = [];
    const items: Array<Record<string, unknown>> = [];
    for (const tier of state.retailSpecs.tiers) {
      const cap = toPositiveInt(state.specCaps[tier.value] ?? "");
      if (cap === undefined) return "";
      specs.push({ [state.retailSpecs.specKey]: tier.value });
      items.push({
        meter: "output_tokens",
        basis: COST_BASES.output_tokens,
        max_per_unit: cap,
        when: { [state.retailSpecs.specKey]: tier.value },
        tiers: [{ price_micro: price }],
      });
    }
    return JSON.stringify({ ...header, specs, items });
  }
  const crossToken = retailModel ? isCrossMeterTokenMode(retailModel, state.mode) : false;
  const items: Array<Record<string, unknown>> = [];
  for (const meter of costMeters(state.modality, state.mode)) {
    const value = state.prices[meter]?.trim();
    if (!value) continue;
    const price = toMicroDecimal(value);
    if (price === undefined) return "";
    const entry: Record<string, unknown> = {
      meter,
      basis: COST_BASES[meter],
      tiers: [{ price_micro: price }],
    };
    const capRaw = state.maxPerUnit[meter]?.trim();
    if (crossToken) {
      const cap = toPositiveInt(capRaw ?? "");
      if (cap === undefined) return "";
      entry.max_per_unit = cap;
    } else if (capRaw) {
      const cap = toPositiveInt(capRaw);
      if (cap === undefined) return "";
      entry.max_per_unit = cap;
    }
    items.push(entry);
  }
  return items.length ? JSON.stringify({ ...header, items }) : "";
}

function retailItems(model: RetailModelLike): FlatItem[] | undefined {
  if (model.billing_mode === "per_call") return [{ meter: "calls", basis: 1, price: model.fixed_micro ?? 0 }];
  if (model.billing_mode === "items") {
    const unit = extractSimpleRetailUnit(model);
    if (unit) return [{ meter: unit.meter, basis: unit.basis, price: unit.priceMicro }];
    const book = parseObject(model.retail_spec_json ?? "");
    return book?.v === 1 && onlyKeys(book, ["v", "items"]) ? flatItems(book.items) : undefined;
  }
  return [
    { meter: "input_tokens", basis: 1_000_000, price: model.input_micro_per_1m ?? 0 },
    { meter: "output_tokens", basis: 1_000_000, price: model.output_micro_per_1m ?? 0 },
    { meter: "cache_read_tokens", basis: 1_000_000, price: model.cache_read_micro_per_1m ?? 0 },
    { meter: "cache_write_tokens", basis: 1_000_000, price: model.cache_write_micro_per_1m ?? 0 },
  ];
}

function quote(items: FlatItem[], quantities: Map<string, number>, num: bigint, den: bigint): bigint {
  return items.reduce((total, { meter, price, basis }) => {
    const denominator = BigInt(basis) * den;
    const numerator = BigInt(quantities.get(meter) ?? 0) * BigInt(price) * num;
    return total + (numerator + denominator - 1n) / denominator;
  }, 0n);
}

export type RouteMarginEstimate =
  | { status: "cost_unknown" }
  | { status: "monthly"; costMicro: number }
  | {
    status: "healthy" | "low_margin" | "lossy";
    marginBps: number | null;
    retailMicro: number;
    costMicro: number;
    worstSpec?: string;
  };

function evaluateFlatPair(
  modality: string,
  retail: FlatItem[],
  cost: FlatItem[],
  num: bigint,
  den: bigint,
  floor: bigint,
): Extract<RouteMarginEstimate, { status: "healthy" | "low_margin" | "lossy" }> | null {
  if (cost.some(({ meter }) => !isMeter(meter)) || retail.some(({ meter }) => !isMeter(meter))) return null;
  const singleRetail = retail.length === 1 ? retail[0] : null;
  const hasMismatch = singleRetail ? cost.some(({ meter }) => meter !== singleRetail.meter) : false;

  const quantities = new Map<string, number>();
  let crossMeter = false;
  if (singleRetail && (singleRetail.meter === "calls" || hasMismatch)) {
    crossMeter = hasMismatch;
    if (hasMismatch) {
      quantities.set(singleRetail.meter, singleRetail.basis);
      for (const item of cost) {
        if (item.meter === singleRetail.meter) continue;
        const cap = item.maxPerUnit ?? (singleRetail.meter === "calls" ? item.max : undefined);
        if (!cap) return null;
        quantities.set(item.meter, cap);
      }
    }
  }
  if (!crossMeter) {
    quantities.set("calls", 1);
    quantities.set("input_tokens", 10_000);
    quantities.set("output_tokens", modality === "embedding" ? 0 : 2000);
    quantities.set("cache_read_tokens", 0);
    quantities.set("cache_write_tokens", 0);
    for (const { meter, basis } of [...retail, ...cost]) {
      if (!quantities.has(meter)) quantities.set(meter, basis);
    }
  }

  const retailMicro = quote(retail, quantities, 1n, 1n);
  const costMicro = quote(cost, quantities, num, den);
  if (retailMicro > MAX_MICRO || costMicro > MAX_MICRO) return null;
  const scaledProfit = (retailMicro - costMicro) * 10_000n;
  const marginBps = retailMicro === 0n ? null : Number(
    scaledProfit >= 0n ? scaledProfit / retailMicro : (scaledProfit - retailMicro + 1n) / retailMicro,
  );
  const failsFloor = (floorBps: bigint) => {
    if (crossMeter) return scaledProfit < retailMicro * floorBps;
    return cost.some((item) => {
      const sale = retail.find(({ meter }) => meter === item.meter);
      if (!sale) return item.price > 0;
      return BigInt(sale.price) * BigInt(item.basis) * den * (10_000n - floorBps) <
        BigInt(item.price) * BigInt(sale.basis) * num * 10_000n;
    });
  };
  const status = scaledProfit < 0n || failsFloor(0n) ? "lossy" :
    scaledProfit < retailMicro * floor || failsFloor(floor) ? "low_margin" : "healthy";
  return { status, marginBps, retailMicro: Number(retailMicro), costMicro: Number(costMicro) };
}

export function estimateRouteMargin(
  model: RetailModelLike,
  costSpecJSON: string,
  baseCurrency: string,
  fxRatePPM: number,
  marginFloorBPS: number,
): RouteMarginEstimate {
  const unknown = { status: "cost_unknown" } as const;
  const data = parseObject(costSpecJSON);
  if (!data || data.v !== 1 || !isCurrency(data.currency) || !isCurrency(baseCurrency) ||
    !onlyKeys(data, ["v", "currency", "specs", "items", "monthly_fee_micro", "fixed_rate_ppm"])) return unknown;
  const fixedRate = data.fixed_rate_ppm ?? 0;
  if (!isMicro(fixedRate)) return unknown;
  const crossCurrency = data.currency !== baseCurrency;
  const rate = fixedRate || fxRatePPM;
  if (crossCurrency && (!Number.isInteger(rate) || rate < 4_000_000 || rate > 10_000_000)) return unknown;
  if (!crossCurrency && fixedRate) return unknown;
  const [num, den] = !crossCurrency ? [1n, 1n] : data.currency === "USD" ? [BigInt(rate), SCALE] : [SCALE, BigInt(rate)];
  if (isMicro(data.monthly_fee_micro) && data.monthly_fee_micro > 0) {
    if (data.items != null && (!Array.isArray(data.items) || data.items.length !== 0)) return unknown;
    const monthly = (BigInt(data.monthly_fee_micro) * num + den - 1n) / den;
    return monthly <= MAX_MICRO ? { status: "monthly", costMicro: Number(monthly) } : unknown;
  }
  if (data.monthly_fee_micro !== undefined && data.monthly_fee_micro !== 0) return unknown;

  const floor = BigInt(marginFloorBPS);
  const retailSpecs = extractSimpleRetailSpecs(model);
  if (retailSpecs) {
    if (!Array.isArray(data.items) || data.items.length === 0) return unknown;
    const parsedCostItems: FlatItem[] = [];
    for (const rawItem of data.items) {
      const parsed = parseItem(rawItem, true);
      if (!parsed) return unknown;
      parsedCostItems.push(parsed);
    }
    let worst: Extract<RouteMarginEstimate, { status: "healthy" | "low_margin" | "lossy" }> | null = null;
    for (const tier of retailSpecs.tiers) {
      const matched = parsedCostItems.filter((i) => !i.when || i.when[retailSpecs.specKey] === tier.value);
      if (matched.length === 0) return unknown;
      const evaluated = evaluateFlatPair(
        model.modality,
        [{ meter: retailSpecs.meter, basis: retailSpecs.basis, price: tier.priceMicro }],
        matched,
        num,
        den,
        floor,
      );
      if (!evaluated) return unknown;
      const withSpec = { ...evaluated, worstSpec: tier.value };
      if (!worst || compareSeverity(withSpec, worst) < 0) worst = withSpec;
    }
    return worst ?? unknown;
  }

  if (data.specs !== undefined) return unknown;
  const cost = flatItems(data.items);
  const retail = retailItems(model);
  if (!cost || !retail || retail.some(({ price }) => !isMicro(price))) return unknown;
  return evaluateFlatPair(model.modality, retail, cost, num, den, floor) ?? unknown;
}

function compareSeverity(
  a: Extract<RouteMarginEstimate, { status: "healthy" | "low_margin" | "lossy" }>,
  b: Extract<RouteMarginEstimate, { status: "healthy" | "low_margin" | "lossy" }>,
): number {
  const rank = { lossy: 0, low_margin: 1, healthy: 2 };
  if (rank[a.status] !== rank[b.status]) return rank[a.status] - rank[b.status];
  return (a.marginBps ?? 0) - (b.marginBps ?? 0);
}
