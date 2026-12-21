import { Check, Columns3, Copy } from "lucide-react";
import { Button } from "@/components/ui";
import { ModelCatalogCard } from "@/components/ui/model-catalog-card";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import type { CatalogRow } from "./catalog";
import { DocsMetricBadges } from "./DocsMetricBadges";
import { DocsModelPrice } from "./DocsModelPrice";
import type { PriceUnit, PublicModelMetric } from "./m6-types";

export function DocsCompareToggle({ id, checked, disabled, onToggle }: {
  id: string;
  checked: boolean;
  disabled: boolean;
  onToggle: () => void;
}) {
  const ts = useStorefrontText();
  return (
    <Button size="sm" variant={checked ? "secondary" : "ghost"} aria-pressed={checked} disabled={disabled}
      aria-label={`${ts("sfCompare")} ${id}`} data-testid={`docs-compare-model-${id}`}
      onClick={(event) => { event.stopPropagation(); onToggle(); }}>
      <Columns3 className="size-3.5" aria-hidden="true" />{ts("sfCompare")}
    </Button>
  );
}

export function DocsModelCard({ model, metric, currency, priceUnit, selected, copied, onCopyId, onOpenDetails, comparison }: {
  model: CatalogRow;
  metric?: PublicModelMetric;
  currency: string;
  priceUnit: PriceUnit;
  selected: boolean;
  copied: boolean;
  onCopyId: () => void;
  onOpenDetails: () => void;
  comparison?: { checked: boolean; disabled: boolean; onToggle: () => void };
}) {
  const { t } = useI18n();
  return (
    <ModelCatalogCard entry={model.catalog} selected={selected} testId={`docs-model-card-${model.id}`}
      detailTestId={`docs-model-detail-${model.id}`} onDetails={onOpenDetails}
      signals={metric ? <DocsMetricBadges metric={metric} testId={`docs-metrics-${model.id}`} size="compact" /> : null}
      price={<DocsModelPrice model={model} currency={currency} unit={priceUnit} align="left" />}
      actions={
        <>
          {comparison ? <DocsCompareToggle id={model.id} {...comparison} /> : null}
          <Button size="sm" variant="ghost" onClick={onCopyId}
          aria-label={`${copied ? t("common.copied") : t("docs.copyModelId")} ${model.id}`}
          data-testid={`docs-copy-model-${model.id}`}>
          {copied ? <Check className="size-3.5 text-positive-fg" /> : <Copy className="size-3.5" />}
          {copied ? t("common.copied") : t("docs.copyModelId")}
          </Button>
        </>
      } />
  );
}
