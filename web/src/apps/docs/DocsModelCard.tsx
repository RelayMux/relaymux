import { Check, ChevronRight, Copy } from "lucide-react";
import { Badge, Button } from "@/components/ui";
import { DocsCard } from "@/components/ui/docs-layout";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { MODALITY_LABELS, type CatalogRow } from "./catalog";
import { DocsMetricBadges } from "./DocsMetricBadges";
import { DocsModelPrice } from "./DocsModelPrice";
import type { PriceUnit, PublicModelMetric } from "./m6-types";

export function DocsModelCard({
  model,
  metric,
  currency,
  priceUnit,
  selected,
  copied,
  onCopyId,
  onSelect,
  onOpenDetails,
}: {
  model: CatalogRow;
  metric?: PublicModelMetric;
  currency: string;
  priceUnit: PriceUnit;
  selected: boolean;
  copied: boolean;
  onCopyId: () => void;
  onSelect: () => void;
  onOpenDetails: () => void;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();

  return (
    <DocsCard
      hoverable
      data-testid={`docs-model-card-${model.id}`}
      className="min-w-0 cursor-pointer"
      aria-current={selected ? "true" : undefined}
      onClick={onSelect}
    >
      <div className="flex min-w-0 flex-col gap-3">
        <div className="flex min-w-0 items-start justify-between gap-3">
          <div className="min-w-0">
            <div className="break-all text-[14px] font-medium text-arco-text-1 tabular-mono">
              {model.id}
            </div>
            {model.displayName && model.displayName !== model.id ? (
              <div className="mt-0.5 text-[12px] text-arco-text-2">{model.displayName}</div>
            ) : null}
          </div>
          <Badge tone={selected ? "accent" : undefined} className="shrink-0 text-[12px]">
            {selected ? <Check className="h-3 w-3" aria-hidden="true" /> : null}
            {t(MODALITY_LABELS[model.modality])}
          </Badge>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 text-[12px]">
          <span className="min-w-0 break-all text-arco-text-3 tabular-mono">
            {model.endpoint}
          </span>
          <div className="min-w-0 text-right text-arco-text-1">
            <DocsModelPrice model={model} currency={currency} unit={priceUnit} align="right" />
          </div>
        </div>

        {metric ? (
          <DocsMetricBadges
            metric={metric}
            testId={`docs-metrics-${model.id}`}
            size="compact"
          />
        ) : null}

        <div className="flex flex-wrap gap-1">
          {model.capabilities.map((cap) => (
            <Badge key={cap} tone="neutral" className="text-[12px]">
              {tx(cap)}
            </Badge>
          ))}
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-arco-border-2 pt-3">
          <Button
            size="sm"
            variant="secondary"
            onClick={(event) => {
              event.stopPropagation();
              onCopyId();
            }}
            aria-label={`${copied ? t("common.copied") : t("docs.copyModelId")} ${model.id}`}
            data-testid={`docs-copy-model-${model.id}`}
          >
            {copied ? (
              <Check className="h-3.5 w-3.5 text-arco-success-6" />
            ) : (
              <Copy className="h-3.5 w-3.5" />
            )}
            <span>{copied ? t("common.copied") : t("docs.copyModelId")}</span>
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onClick={(event) => {
              event.stopPropagation();
              onOpenDetails();
            }}
            aria-label={`${t("docs.modelDetails")} ${model.id}`}
            data-testid={`docs-model-detail-${model.id}`}
          >
            <span>{t("docs.modelDetails")}</span>
            <ChevronRight className="h-3.5 w-3.5" />
          </Button>
        </div>
      </div>
    </DocsCard>
  );
}
