import { Badge } from "@/components/ui";
import { ModelCatalogCard } from "@/components/ui/model-catalog-card";
import type { ModelCatalogEntry } from "@/components/ui/model-catalog-data";
import { useI18n } from "@/i18n";
import { CopyModelIdButton } from "./PortalMarketCopy";
import { MarketHealthCell } from "./PortalMarketHealth";
import { MarketPrice } from "./PortalMarketPrice";
import type { MarketModelMetric, PriceUnit } from "./PortalMarketUtils";
import type { PortalModelItem } from "./types";

export function PortalMarketCard({ model, entry, currency, unit, metric, onDetails }: {
  model: PortalModelItem;
  entry: ModelCatalogEntry;
  currency: string;
  unit: PriceUnit;
  metric?: MarketModelMetric;
  onDetails: (model: PortalModelItem) => void;
}) {
  const { t } = useI18n();
  return (
    <ModelCatalogCard entry={entry} testId={`portal-model-card-${model.id}`} detailTestId="portal-model-detail"
      onDetails={() => onDetails(model)}
      price={<MarketPrice model={model} currency={currency} unit={unit} align="left" />}
      signals={<>
        {metric ? <MarketHealthCell metric={metric} modelId={model.id} /> : null}
        <Badge tone={model.available ? "healthy" : "warning"}>
          {t(model.available ? "portal.available" : "portal.restricted")}
        </Badge>
      </>}
      actions={<CopyModelIdButton modelId={model.id} />} />
  );
}
