import { formatMicroAmount } from "@/lib/api";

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

export function formatSignedMicroAmount(micro: number, currency: string): string {
  if (!Number.isFinite(micro) || micro === 0) return formatMicroAmount(0, currency);
  if (micro > 0) return `+${formatMicroAmount(micro, currency)}`;
  return `-${formatMicroAmount(Math.abs(micro), currency)}`;
}

export function formatBpsPercent(bps: number): string {
  if (!Number.isFinite(bps)) return "0.0%";
  return `${(bps / 100).toFixed(1)}%`;
}
