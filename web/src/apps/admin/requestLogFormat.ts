import {
  formatOutputTps,
  formatUsageDuration,
  requestOutputTps,
} from "@/lib/usage-trend";
import type { AdminMessageKey } from "./i18n";
import type { AdminUsageItem, SessionSource } from "./types";

export const sourceLabels = {
  explicit: "logsSessionExplicit",
  fingerprint: "logsSessionFingerprint",
  random: "logsSessionRandom",
  "": "logsSessionNone",
} as const satisfies Record<SessionSource | "", AdminMessageKey>;

/** Known per-request first-token or total duration; 0/absent renders as a gap. */
export function formatLogDuration(ms: number | null | undefined): string {
  if (ms === null || ms === undefined) return "--";
  const value = Number(ms);
  if (!Number.isFinite(value) || value <= 0) return "--";
  return formatUsageDuration(value);
}

export function requestGenerationTps(row: AdminUsageItem): number | null {
  const tps = requestOutputTps(row);
  if (tps === null || tps === undefined) return null;
  const value = Number(tps);
  return Number.isFinite(value) ? value : null;
}

export function formatLogOutputTps(row: AdminUsageItem): string {
  const tps = requestGenerationTps(row);
  return tps === null ? "--" : formatOutputTps(tps);
}
