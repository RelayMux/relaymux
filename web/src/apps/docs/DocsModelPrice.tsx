import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { useReferenceMoney } from "@/lib/display-currency-context";
import { parseRetailSpec } from "@/lib/retail-spec";
import type { CatalogRow } from "./catalog";
import { formatTokenPrice } from "./m6-pricing";
import type { PriceUnit } from "./m6-types";

export function DocsModelPrice({
  model,
  currency,
  unit,
  align = "left",
}: {
  model: CatalogRow;
  currency: string;
  unit: PriceUnit;
  align?: "left" | "right";
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const referenceMoney = useReferenceMoney();
  const details = parseRetailSpec(model.retailSpecJson, currency, {
    perCall: tx("surface.retailPerCall"),
    perUnit: tx("surface.retailPerUnit"),
  });
  const title = details.length > 0 ? details.join(" · ") : undefined;
  const unitLabel = unit === "1m" ? t("portal.per1m") : t("docs.per1k");

  if (details.length > 1) {
    return (
      <div
        className={
          align === "right"
            ? "flex flex-col items-end gap-0.5"
            : "flex flex-col gap-0.5"
        }
        title={title}
      >
        {details.map((line, idx) => (
          <span
            key={`${model.id}-${idx}`}
            className="whitespace-nowrap text-[12px] text-fg tabular-mono"
          >
            {line}
          </span>
        ))}
      </div>
    );
  }

  if (model.billingMode === "per_call") {
    return (
      <span className="whitespace-nowrap" title={title}>
        <span className="tabular-mono">{referenceMoney(model.fixedMicro, currency)}</span>{" "}
        <span className="text-fg-2">{t("portal.perCall")}</span>
      </span>
    );
  }

  if (model.billingMode === "items") {
    return details.length > 0 ? (
      <span className="whitespace-nowrap text-[12px] text-fg tabular-mono" title={title}>
        {details[0]}
      </span>
    ) : (
      <span className="text-fg-2">{t("portal.tieredItemized")}</span>
    );
  }

  return (
    <span className="whitespace-nowrap" title={title}>
      <span className="tabular-mono">
        {unit === "1m" ? referenceMoney(model.inputMicroPer1m, currency) : formatTokenPrice(model.inputMicroPer1m, currency, unit)}
      </span>
      <span className="text-fg-3"> / </span>
      <span className="tabular-mono">
        {unit === "1m" ? referenceMoney(model.outputMicroPer1m, currency) : formatTokenPrice(model.outputMicroPer1m, currency, unit)}
      </span>{" "}
      <span className="text-fg-2">{unitLabel}</span>
    </span>
  );
}
