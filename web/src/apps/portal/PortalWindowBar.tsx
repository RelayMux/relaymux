import { formatMicroAmount, formatRelativeReset } from "@/lib/api";
import type { PortalWindowUsage } from "./types";

export function PortalWindowBar({
  w,
  currency,
}: {
  w: PortalWindowUsage;
  currency: string;
}) {
  const usedTotal = w.used_micro + w.held_micro;
  const pct =
    w.limit_micro > 0 ? Math.min(100, Math.round((usedTotal * 1000) / w.limit_micro) / 10) : 0;
  return (
    <div>
      <div className="flex items-baseline justify-between gap-2 text-[12px] tabular-mono">
        <span className="font-medium text-primary">
          {w.window_kind.toUpperCase()} · {formatMicroAmount(usedTotal, currency)}{" "}
          <span className="font-normal text-tertiary">
            / {formatMicroAmount(w.limit_micro, currency)}
          </span>
        </span>
        <span className="text-secondary">
          {pct.toFixed(1)}% · resets in {formatRelativeReset(w.window_end)}
        </span>
      </div>
      <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-elevated">
        <div className="h-full bg-accent" style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}
