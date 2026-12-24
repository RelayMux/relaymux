import { useI18n } from "@/i18n";
import { useReferenceMoney } from "@/lib/display-currency-context";
import { useMarketText } from "@/i18n/market";
import { useSurfaceText } from "@/i18n/surface";
import { parseRetailSpec } from "@/lib/retail-spec";
import {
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
  const referenceMoney = useReferenceMoney();
  const tx = useSurfaceText();
  const mtx = useMarketText();
  const alignClass = align === "right" ? "items-end text-right" : "items-start text-left";

  if (model.billing_mode === "per_call") {
    return (
      <span className={`whitespace-nowrap ${align === "right" ? "text-right" : "text-left"}`}>
        <span className="tabular-mono">{referenceMoney(model.fixed_micro, currency)}</span>{" "}
        <span className="text-fg-2">{t("portal.perCall")}</span>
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
      referenceMoney,
    );
    if (lines.length === 0) {
      return <span className="text-fg-2">{t("portal.tieredItemized")}</span>;
    }
    return (
      <div className={`flex flex-col gap-0.5 ${alignClass}`}>
        {lines.map((line, idx) => (
          <span
            key={`${model.id}-item-${idx}`}
            className="break-words text-[12px] text-fg tabular-mono"
          >
            {line}
          </span>
        ))}
      </div>
    );
  }

  const unitLabel = unit === "1K" ? mtx("market.per1K") : mtx("market.per1M");
  const input = referenceMoney(model.input_micro_per_1m, currency, unit === "1K" ? 6 : undefined, unit === "1K" ? 1000 : 1);
  const output = referenceMoney(model.output_micro_per_1m, currency, unit === "1K" ? 6 : undefined, unit === "1K" ? 1000 : 1);
  const pairLabel = `${mtx("market.inputPrice")} / ${mtx("market.outputPrice")}`;

  return (
    <span className="whitespace-nowrap" title={`${pairLabel}: ${input} / ${output} ${unitLabel}`}>
      <span className="tabular-mono">{input}</span>
      <span className="text-fg-3"> / </span>
      <span className="tabular-mono">{output}</span>{" "}
      <span className="text-fg-2">{unitLabel}</span>
    </span>
  );
}
