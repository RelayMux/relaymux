import { formatMicroAmount } from "@/lib/api";
import type { ReferenceMoney } from "@/lib/display-currency-context";

export function formatDurationMs(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms) || ms < 0) return "--";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  const totalSeconds = ms / 1000;
  if (totalSeconds < 60) return `${totalSeconds.toFixed(1).replace(/\.0$/, "")} s`;
  const totalMinutes = Math.floor(totalSeconds / 60);
  const seconds = Math.round(totalSeconds % 60);
  if (totalMinutes >= 60) {
    const hours = Math.floor(totalMinutes / 60);
    const minutes = totalMinutes % 60;
    return `${hours}h ${minutes}m`;
  }
  return `${totalMinutes}m ${seconds}s`;
}

export function resolveTaskDurationMs(task: {
  duration_ms?: number | null;
  created_at?: string;
  completed_at?: string;
  status?: string;
}): number {
  if (typeof task.duration_ms === "number" && Number.isFinite(task.duration_ms)) {
    return Math.max(0, task.duration_ms);
  }
  if (!task.created_at) return 0;
  const start = new Date(task.created_at).getTime();
  if (!Number.isFinite(start)) return 0;
  const terminal = task.status === "completed" || task.status === "failed" || task.status === "cancelled";
  const end = terminal
    ? task.completed_at
      ? new Date(task.completed_at).getTime()
      : start
    : Date.now();
  if (!Number.isFinite(end)) return 0;
  return Math.max(0, end - start);
}

export function formatUsageMoney(
  micro: number | string,
  recordedCurrency: string | undefined,
  ledgerCurrency: string,
  referenceMoney: ReferenceMoney,
) {
  const source = recordedCurrency || ledgerCurrency;
  const exact = typeof micro === "number" && !Number.isSafeInteger(micro) ? "" : String(micro);
  const original = formatMicroAmount(exact, source);
  // A current display quote only applies to amounts in the current ledger currency.
  const value = source === ledgerCurrency ? referenceMoney(exact, source, 4) : original;
  return { value, original: value === original ? undefined : original };
}

export function formatSignedMicroAmount(micro: number, currency: string, referenceMoney: ReferenceMoney): string {
  const value = referenceMoney(micro, currency);
  if (micro <= 0 || value === "—") return value;
  return value.startsWith("≈ ") ? `≈ +${value.slice(2)}` : `+${value}`;
}

export function formatBpsPercent(bps: number): string {
  if (!Number.isFinite(bps)) return "0.0%";
  return `${(bps / 100).toFixed(1)}%`;
}
