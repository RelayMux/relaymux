export interface TierTrafficOverrideRow {
  tierSlug: string;
  userMaxConcurrency: string;
  userRpmLimit: string;
  userTpmLimit: string;
  userQueueWaitMs: string;
}

export interface ModelTrafficPolicyFormState {
  userMaxConcurrency: string;
  userRpmLimit: string;
  userTpmLimit: string;
  userQueueWaitMs: string;
  retryTimes: string;
  retryBackoffMs: string;
  tierOverrides: TierTrafficOverrideRow[];
}

interface RawTierTrafficLimit {
  user_max_concurrency?: number;
  user_rpm_limit?: number;
  user_tpm_limit?: number;
  user_queue_wait_ms?: number;
}

interface RawModelTrafficPolicy extends RawTierTrafficLimit {
  retry_times?: number;
  retry_backoff_ms?: number;
  tier_overrides?: Record<string, RawTierTrafficLimit>;
}

function numToInput(n?: number): string {
  return typeof n === "number" && Number.isFinite(n) && n > 0 ? String(Math.trunc(n)) : "";
}

function parseNonNegInt(raw: string): number | null {
  const trimmed = raw.trim();
  if (!trimmed) return 0;
  if (!/^\d+$/.test(trimmed)) return null;
  const n = Number(trimmed);
  return Number.isSafeInteger(n) && n >= 0 ? n : null;
}

export function parseModelTrafficPolicyForm(raw?: string): ModelTrafficPolicyFormState {
  const empty: ModelTrafficPolicyFormState = {
    userMaxConcurrency: "",
    userRpmLimit: "",
    userTpmLimit: "",
    userQueueWaitMs: "",
    retryTimes: "",
    retryBackoffMs: "",
    tierOverrides: [],
  };
  if (!raw || raw.trim() === "" || raw.trim() === "{}") return empty;
  try {
    const parsed = JSON.parse(raw) as RawModelTrafficPolicy;
    if (!parsed || typeof parsed !== "object") return empty;
    const rows: TierTrafficOverrideRow[] = [];
    if (parsed.tier_overrides && typeof parsed.tier_overrides === "object") {
      for (const [slug, ov] of Object.entries(parsed.tier_overrides)) {
        if (!slug.trim() || !ov || typeof ov !== "object") continue;
        rows.push({
          tierSlug: slug.trim().toLowerCase(),
          userMaxConcurrency: numToInput(ov.user_max_concurrency),
          userRpmLimit: numToInput(ov.user_rpm_limit),
          userTpmLimit: numToInput(ov.user_tpm_limit),
          userQueueWaitMs: numToInput(ov.user_queue_wait_ms),
        });
      }
    }
    return {
      userMaxConcurrency: numToInput(parsed.user_max_concurrency),
      userRpmLimit: numToInput(parsed.user_rpm_limit),
      userTpmLimit: numToInput(parsed.user_tpm_limit),
      userQueueWaitMs: numToInput(parsed.user_queue_wait_ms),
      retryTimes: numToInput(parsed.retry_times),
      retryBackoffMs: numToInput(parsed.retry_backoff_ms),
      tierOverrides: rows,
    };
  } catch {
    return empty;
  }
}

export function hasCustomTrafficPolicy(state: ModelTrafficPolicyFormState): boolean {
  return Boolean(
    state.userMaxConcurrency.trim() ||
    state.userRpmLimit.trim() ||
    state.userTpmLimit.trim() ||
    state.userQueueWaitMs.trim() ||
    state.retryTimes.trim() ||
    state.retryBackoffMs.trim() ||
    state.tierOverrides.length > 0,
  );
}

export function buildTrafficPolicyJSON(state: ModelTrafficPolicyFormState): { json: string; valid: boolean } {
  const conc = parseNonNegInt(state.userMaxConcurrency);
  const rpm = parseNonNegInt(state.userRpmLimit);
  const tpm = parseNonNegInt(state.userTpmLimit);
  const waitMs = parseNonNegInt(state.userQueueWaitMs);
  const retryTimes = parseNonNegInt(state.retryTimes);
  const retryBackoffMs = parseNonNegInt(state.retryBackoffMs);
  if (
    conc === null || rpm === null || tpm === null || waitMs === null ||
    retryTimes === null || retryBackoffMs === null
  ) {
    return { json: "{}", valid: false };
  }
  if (waitMs > 10_000 || retryTimes > 3) return { json: "{}", valid: false };
  if (retryBackoffMs > 0 && (retryBackoffMs < 50 || retryBackoffMs > 2000)) {
    return { json: "{}", valid: false };
  }

  const out: RawModelTrafficPolicy = {};
  if (conc > 0) out.user_max_concurrency = conc;
  if (rpm > 0) out.user_rpm_limit = rpm;
  if (tpm > 0) out.user_tpm_limit = tpm;
  if (waitMs > 0) out.user_queue_wait_ms = waitMs;
  if (retryTimes > 0) out.retry_times = retryTimes;
  if (retryBackoffMs > 0) out.retry_backoff_ms = retryBackoffMs;

  if (state.tierOverrides.length > 0) {
    const map: Record<string, RawTierTrafficLimit> = {};
    for (const row of state.tierOverrides) {
      const slug = row.tierSlug.trim().toLowerCase();
      if (!slug || map[slug]) return { json: "{}", valid: false };
      const rConc = parseNonNegInt(row.userMaxConcurrency);
      const rRpm = parseNonNegInt(row.userRpmLimit);
      const rTpm = parseNonNegInt(row.userTpmLimit);
      const rWait = parseNonNegInt(row.userQueueWaitMs);
      if (rConc === null || rRpm === null || rTpm === null || rWait === null || rWait > 10_000) {
        return { json: "{}", valid: false };
      }
      const entry: RawTierTrafficLimit = {};
      if (rConc > 0) entry.user_max_concurrency = rConc;
      if (rRpm > 0) entry.user_rpm_limit = rRpm;
      if (rTpm > 0) entry.user_tpm_limit = rTpm;
      if (rWait > 0) entry.user_queue_wait_ms = rWait;
      if (Object.keys(entry).length > 0) map[slug] = entry;
    }
    if (Object.keys(map).length > 0) out.tier_overrides = map;
  }

  return { json: Object.keys(out).length > 0 ? JSON.stringify(out) : "{}", valid: true };
}
