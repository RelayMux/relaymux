import { CatalogPriceComparison } from "@/components/ui";
import type { CatalogRow } from "./catalog";
import type { PriceUnit } from "./m6-types";

export function DocsModelPrice({ model, currency, unit, align = "left", showSource }: {
  model: CatalogRow;
  currency: string;
  unit: PriceUnit;
  align?: "left" | "right";
  showSource?: boolean;
}) {
  return <CatalogPriceComparison model={model.pricing} currency={currency} unit={unit} align={align} showSource={showSource} />;
}
