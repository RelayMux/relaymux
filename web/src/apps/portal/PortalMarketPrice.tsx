import { CatalogPriceComparison } from "@/components/ui";
import type { PriceUnit } from "./PortalMarketUtils";
import type { PortalModelItem } from "./types";

export function MarketPrice({ model, currency, unit, align = "right", showSource }: {
  model: PortalModelItem;
  currency: string;
  unit: PriceUnit;
  align?: "left" | "right";
  showSource?: boolean;
}) {
  return <CatalogPriceComparison model={model} currency={currency} unit={unit} align={align} showSource={showSource} />;
}
