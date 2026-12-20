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

type Meter = keyof typeof COST_BASES;
type Currency = "CNY" | "USD";
export type CostMode = "token" | "call" | "metered" | "monthly";

export interface CostSpecForm {
  modality: string;
  mode: CostMode;
  currency: Currency;
  prices: Partial<Record<Meter, string>>;
  monthlyFee: string;
  isAdvanced: boolean;
  raw: string;
}

const MODALITY_METERS: Record<string, readonly Meter[]> = {
  llm: ["input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens"],
  embedding: ["input_tokens"],
  rerank: ["calls"],
  image: ["calls", "images"],
  video: ["calls", "output_video_ms"],
  audio: ["calls", "audio_ms", "characters"],
};

export function costModes(modality: string): readonly CostMode[] {
  if (modality === "llm") return ["token", "call", "monthly"];
  if (modality === "embedding") return ["token", "call"];
  return ["metered", "monthly"];
}

export function costMeters(modality: string, mode: CostMode): readonly Meter[] {
  if (mode === "monthly") return [];
  if (mode === "call") return ["calls"];
  return MODALITY_METERS[modality] ?? ["calls"];
}

const SCALE = 1_000_000n;
const MAX_MICRO = BigInt(Number.MAX_SAFE_INTEGER);
const isCurrency = (v: unknown): v is Currency => v === "USD" || v === "CNY";
const isMicro = (v: unknown): v is number => typeof v === "number" && Number.isSafeInteger(v) && v >= 0;
const isMeter = (v: unknown): v is Meter => typeof v === "string" && Object.hasOwn(COST_BASES, v);

function toMicro(value: string): number | undefined {
  const match = /^(\d{0,16})(?:\.(\d{0,6}))?$/.exec(value.trim());
  if (!match || (!match[1] && !match[2])) return undefined;
  const result = BigInt(match[1]) * SCALE + BigInt((match[2] ?? "").padEnd(6, "0"));
  return result <= MAX_MICRO ? Number(result) : undefined;
}

function fromMicro(value: number): string {
  const micro = BigInt(value);
  const fraction = String(micro % SCALE).padStart(6, "0").replace(/0+$/, "");
  return fraction ? `${micro / SCALE}.${fraction}` : String(micro / SCALE);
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

type FlatItem = { meter: string; basis: number; price: number };

function flatItems(value: unknown): FlatItem[] | undefined {
  if (!Array.isArray(value) || value.length === 0 || value.length > 64) return undefined;
  const items: FlatItem[] = [];
  const meters = new Set<string>();
  for (const entry of value) {
    if (!isObject(entry) || !onlyKeys(entry, ["meter", "basis", "tiers"]) ||
      typeof entry.meter !== "string" || !isMicro(entry.basis) || entry.basis === 0 ||
      !Array.isArray(entry.tiers) || entry.tiers.length !== 1 || meters.has(entry.meter)) return undefined;
    const tier: unknown = entry.tiers[0];
    if (!isObject(tier) || !onlyKeys(tier, ["price_micro", "through"]) ||
      !isMicro(tier.price_micro) || (tier.through !== undefined && tier.through !== 0)) return undefined;
    meters.add(entry.meter);
    items.push({ meter: entry.meter, basis: entry.basis, price: tier.price_micro });
  }
  return items;
}

export function parseCostSpecJSON(raw: string, modality: string, defaultCurrency = "CNY"): CostSpecForm {
  const modes = costModes(modality);
  const data = parseObject(raw);
  const form: CostSpecForm = {
    modality, mode: modes[0], currency: isCurrency(defaultCurrency) ? defaultCurrency : "CNY",
    prices: {}, monthlyFee: "", isAdvanced: false, raw,
  };
  if (!raw.trim() || (data && Object.keys(data).length === 0)) return form;

  const advanced = { ...form, isAdvanced: true };
  if (!data || data.v !== 1 || !isCurrency(data.currency) ||
    !onlyKeys(data, ["v", "currency", "items", "monthly_fee_micro"])) return advanced;
  form.currency = data.currency;
  if (isMicro(data.monthly_fee_micro) && data.monthly_fee_micro > 0) {
    if (!modes.includes("monthly") || (data.items != null && (!Array.isArray(data.items) || data.items.length !== 0))) return advanced;
    return { ...form, mode: "monthly", monthlyFee: fromMicro(data.monthly_fee_micro) };
  }
  if (data.monthly_fee_micro !== undefined && data.monthly_fee_micro !== 0) return advanced;
  const items = flatItems(data.items);
  if (!items) return advanced;
  const mode = modes.includes("call") && items.length === 1 && items[0].meter === "calls" ? "call" : form.mode;
  const allowed = costMeters(modality, mode);
  for (const item of items) {
    if (!isMeter(item.meter) || !allowed.includes(item.meter) || COST_BASES[item.meter] !== item.basis) return advanced;
    form.prices[item.meter] = fromMicro(item.price);
  }
  return { ...form, mode };
}

export function buildCostSpecJSON(state: CostSpecForm): string {
  if (state.isAdvanced) return state.raw;
  const header = { v: 1, currency: state.currency };
  if (state.mode === "monthly") {
    const fee = toMicro(state.monthlyFee);
    return fee ? JSON.stringify({ ...header, monthly_fee_micro: fee }) : "";
  }
  const items = [];
  for (const meter of costMeters(state.modality, state.mode)) {
    const value = state.prices[meter]?.trim();
    if (!value) continue;
    const price = toMicro(value);
    if (price === undefined) return "";
    items.push({ meter, basis: COST_BASES[meter], tiers: [{ price_micro: price }] });
  }
  return items.length ? JSON.stringify({ ...header, items }) : "";
}

interface RetailModel {
  modality: string;
  billing_mode: string;
  fixed_micro?: number;
  input_micro_per_1m?: number;
  output_micro_per_1m?: number;
  cache_read_micro_per_1m?: number;
  cache_write_micro_per_1m?: number;
  retail_spec_json?: string;
}

function retailItems(model: RetailModel): FlatItem[] | undefined {
  if (model.billing_mode === "per_call") return [{ meter: "calls", basis: 1, price: model.fixed_micro ?? 0 }];
  if (model.billing_mode === "items") {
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
  | { status: "healthy" | "low_margin" | "lossy"; marginBps: number | null; retailMicro: number; costMicro: number };

export function estimateRouteMargin(
  model: RetailModel, costSpecJSON: string, baseCurrency: string, fxRatePPM: number, marginFloorBPS: number,
): RouteMarginEstimate {
  const unknown = { status: "cost_unknown" } as const;
  const data = parseObject(costSpecJSON);
  if (!data || data.v !== 1 || !isCurrency(data.currency) || !isCurrency(baseCurrency) ||
    !onlyKeys(data, ["v", "currency", "items", "monthly_fee_micro", "fixed_rate_ppm"])) return unknown;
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
  const cost = flatItems(data.items);
  const retail = retailItems(model);
  if (!cost || !retail || retail.some(({ price }) => !isMicro(price))) return unknown;
  if (cost.some(({ meter }) => !isMeter(meter)) || retail.some(({ meter }) => !isMeter(meter))) return unknown;
  if (retail.length === 1 && retail[0].meter === "calls" && cost.some(({ meter }) => meter !== "calls")) return unknown;
  const quantities = new Map<string, number>([
    ["calls", 1], ["input_tokens", 10_000], ["output_tokens", model.modality === "embedding" ? 0 : 2000],
    ["cache_read_tokens", 0], ["cache_write_tokens", 0],
  ]);
  for (const { meter, basis } of [...retail, ...cost]) {
    if (!quantities.has(meter)) quantities.set(meter, basis);
  }
  const retailMicro = quote(retail, quantities, 1n, 1n);
  const costMicro = quote(cost, quantities, num, den);
  if (retailMicro > MAX_MICRO || costMicro > MAX_MICRO) return unknown;
  const scaledProfit = (retailMicro - costMicro) * 10_000n;
  const floor = BigInt(marginFloorBPS);
  const marginBps = retailMicro === 0n ? null : Number(
    scaledProfit >= 0n ? scaledProfit / retailMicro : (scaledProfit - retailMicro + 1n) / retailMicro,
  );
  const failsFloor = (floorBps: bigint) => cost.some((item) => {
    const sale = retail.find(({ meter }) => meter === item.meter);
    if (!sale) return item.price > 0;
    return BigInt(sale.price) * BigInt(item.basis) * den * (10_000n - floorBps) <
      BigInt(item.price) * BigInt(sale.basis) * num * 10_000n;
  });
  const status = scaledProfit < 0n || failsFloor(0n) ? "lossy" :
    scaledProfit < retailMicro * floor || failsFloor(floor) ? "low_margin" : "healthy";
  return { status, marginBps, retailMicro: Number(retailMicro), costMicro: Number(costMicro) };
}
