import { useReferenceMoney } from "@/lib/display-currency-context";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { formatRelativeReset } from "@/lib/api";
import { formatQuotaAmount } from "@/lib/quota";
import type { PortalWindowUsage } from "./types";

export function PortalWindowBar({
  w,
  currency,
  unit,
}: {
  w: PortalWindowUsage;
  currency: string;
  unit?: string;
}) {
  const { t, locale } = useI18n();
  const referenceMoney = useReferenceMoney();
  const tx = useSurfaceText();
  const effectiveUnit = w.quota_unit || unit || "money";
  const usedTotal = w.used_micro + w.held_micro;
  const pct =
    w.limit_micro > 0 ? Math.min(100, Math.round((usedTotal * 1000) / w.limit_micro) / 10) : 0;
  const isTotal = w.window_kind === "total";
  const resetRaw = formatRelativeReset(w.window_end);
  const resetLabel = resetRaw === "now" ? tx("surface.now") : resetRaw;
  const kindLabel = isTotal ? t("docs.planWindowTotal") : w.window_kind.toUpperCase();
  return (
    <div>
      <div className="flex flex-wrap items-baseline justify-between gap-2 text-[12px]">
        <span className="font-medium text-fg">
          <span className="tabular-mono">{kindLabel}</span> ·{" "}
          <span className="tabular-mono">
            {formatQuotaAmount(usedTotal, effectiveUnit, currency, referenceMoney, locale)}
          </span>{" "}
          <span className="font-normal text-fg-3">
            /{" "}
            <span className="tabular-mono">
              {formatQuotaAmount(w.limit_micro, effectiveUnit, currency, referenceMoney, locale)}
            </span>
          </span>
        </span>
        <span className="text-fg-2">
          <span className="tabular-mono">{pct.toFixed(1)}%</span>
          {isTotal ? (
            <>
              {" · "}
              {t("portal.expires")}{" "}
              <span className="tabular-mono">{new Date(w.window_end).toLocaleDateString()}</span>
            </>
          ) : (
            <>
              {" · "}
              {t("portal.resetsIn")} <span>{resetLabel}</span>
            </>
          )}
        </span>
      </div>
      <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-hover">
        <div className="h-full bg-primary" style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}
