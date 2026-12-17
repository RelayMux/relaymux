import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { formatMicroAmount, formatRelativeReset } from "@/lib/api";
import type { PortalWindowUsage } from "./types";

export function PortalWindowBar({
  w,
  currency,
}: {
  w: PortalWindowUsage;
  currency: string;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const usedTotal = w.used_micro + w.held_micro;
  const pct =
    w.limit_micro > 0 ? Math.min(100, Math.round((usedTotal * 1000) / w.limit_micro) / 10) : 0;
  const resetRaw = formatRelativeReset(w.window_end);
  const resetLabel = resetRaw === "now" ? tx("surface.now") : resetRaw;
  return (
    <div>
      <div className="flex flex-wrap items-baseline justify-between gap-2 text-[12px]">
        <span className="font-medium text-arco-text-1">
          <span className="tabular-mono">{w.window_kind.toUpperCase()}</span> ·{" "}
          <span className="tabular-mono">{formatMicroAmount(usedTotal, currency)}</span>{" "}
          <span className="font-normal text-arco-text-3">
            / <span className="tabular-mono">{formatMicroAmount(w.limit_micro, currency)}</span>
          </span>
        </span>
        <span className="text-arco-text-2">
          <span className="tabular-mono">{pct.toFixed(1)}%</span> · {t("portal.resetsIn")}{" "}
          <span>{resetLabel}</span>
        </span>
      </div>
      <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-arco-fill-2">
        <div className="h-full bg-arco-primary-6" style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}
