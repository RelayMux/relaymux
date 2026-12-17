import { useI18n } from "@/i18n";
import { useMarketText } from "@/i18n/market";
import { useSurfaceText } from "@/i18n/surface";
import { parseRetailSpec } from "@/lib/retail-spec";
import {
  convertTokenPriceMicro,
  formatPriceMicro,
  type PriceUnit,
} from "./PortalMarketUtils";
import type { PortalModelItem } from "./types";

export function MarketPrice({
  model,
  currency,
  unit,
  align = "right",
}: {
  model: PortalModelItem;
  currency: string;
  unit: PriceUnit;
  align?: "left" | "right";
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const mtx = useMarketText();
  const alignClass = align === "right" ? "items-end text-right" : "items-start text-left";

  if (model.billing_mode === "per_call") {
    return (
      <span className={`whitespace-nowrap ${align === "right" ? "text-right" : "text-left"}`}>
        <span className="tabular-mono">{formatPriceMicro(model.fixed_micro, currency)}</span>{" "}
        <span className="text-arco-text-2">{t("portal.perCall")}</span>
      </span>
    );
  }

  if (model.billing_mode === "items") {
    const lines = parseRetailSpec(
      model.retail_spec_json ?? "",
      currency,
      {
        perCall: tx("surface.retailPerCall"),
        perUnit: tx("surface.retailPerUnit"),
      },
      formatPriceMicro,
    );
    if (lines.length === 0) {
      return <span className="text-arco-text-2">{t("portal.tieredItemized")}</span>;
    }
    return (
      <div className={`flex flex-col gap-0.5 ${alignClass}`}>
        {lines.map((line, idx) => (
          <span
            key={`${model.id}-item-${idx}`}
            className="break-words text-[12px] text-arco-text-1 tabular-mono"
          >
            {line}
          </span>
        ))}
      </div>
    );
  }

  const unitLabel = unit === "1K" ? mtx("market.per1K") : mtx("market.per1M");
  const input = formatPriceMicro(convertTokenPriceMicro(model.input_micro_per_1m, unit), currency);
  const output = formatPriceMicro(convertTokenPriceMicro(model.output_micro_per_1m, unit), currency);
  const pairLabel = `${mtx("market.inputPrice")} / ${mtx("market.outputPrice")}`;

  return (
    <span className="whitespace-nowrap" title={`${pairLabel}: ${input} / ${output} ${unitLabel}`}>
      <span className="tabular-mono">{input}</span>
      <span className="text-arco-text-3"> / </span>
      <span className="tabular-mono">{output}</span>{" "}
      <span className="text-arco-text-2">{unitLabel}</span>
    </span>
  );
}
