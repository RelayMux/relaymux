import { Check, Copy } from "lucide-react";
import type { ReactNode } from "react";
import { Badge, Button, Drawer, ModelVendorIcon } from "@/components/ui";
import { ModelExampleTabs } from "@/components/ui/model-example-tabs";
import { buildModelRequestSnippets } from "@/components/ui/model-request-examples";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { MODALITY_LABELS, type CatalogRow } from "./catalog";
import { useCopyFeedback } from "./m6-copy";
import { DocsMetricBadges } from "./DocsMetricBadges";
import { DocsModelPrice } from "./DocsModelPrice";
import type { PriceUnit, PublicModelMetric } from "./m6-types";

export function DocsModelDrawer({
  model,
  metric,
  currency,
  unit,
  baseUrl,
  onClose,
}: {
  model: CatalogRow | null;
  metric?: PublicModelMetric;
  currency: string;
  unit: PriceUnit;
  baseUrl: string;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const { copiedKey, copyText } = useCopyFeedback();
  const copied = model ? copiedKey === `drawer-${model.id}` : false;

  function field(label: string, value: ReactNode) {
    return (
      <div className="flex flex-wrap items-baseline justify-between gap-2 border-b border-border py-2.5 text-[14px] last:border-b-0">
        <span className="text-[12px] font-medium uppercase tracking-[0.06em] text-fg-3">
          {label}
        </span>
        <span className="min-w-0 text-right text-fg">{value}</span>
      </div>
    );
  }

  return (
    <Drawer
      open={Boolean(model)}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) onClose();
      }}
      title={model ? model.id : t("docs.modelDetails")}
      subtitle={
        model
          ? model.displayName && model.displayName !== model.id
            ? `${model.displayName} · ${t(MODALITY_LABELS[model.modality])}`
            : t(MODALITY_LABELS[model.modality])
          : undefined
      }
    >
      {model ? (
        <div data-testid="docs-model-drawer" className="space-y-6">
          <p className="m-0 text-[14px] text-fg-2">{t("docs.modelDetailsSubtitle")}</p>

          <div>
            <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-fg-3">
              {t("common.modelId")}
            </div>
            <div className="mt-2 flex flex-wrap items-center gap-2">
              <ModelVendorIcon modelId={model.id} series={model.catalog.series} displayName={model.displayName} size="md" />
              <code className="break-all rounded-md bg-hover px-2.5 py-1 text-[12px] text-fg tabular-mono">
                {model.id}
              </code>
              <Button
                size="sm"
                variant="secondary"
                onClick={() => void copyText(`drawer-${model.id}`, model.id)}
                aria-label={`${copied ? t("common.copied") : t("docs.copyModelId")} ${model.id}`}
              >
                {copied ? (
                  <Check className="h-3.5 w-3.5 text-positive-fg" />
                ) : (
                  <Copy className="h-3.5 w-3.5" />
                )}
                <span>{copied ? t("common.copied") : t("docs.copyModelId")}</span>
              </Button>
            </div>
          </div>

          <div>
            {field(t("common.modality"), <Badge className="text-[12px]">{t(MODALITY_LABELS[model.modality])}</Badge>)}
            {field(
              t("docs.endpoint"),
              <span className="break-all text-[12px] text-fg-2 tabular-mono">
                {model.endpoint}
              </span>,
            )}
          </div>

          <section className="space-y-2">
            <h2 className="text-base font-semibold text-fg">
              {t("docs.pricing")}
            </h2>
            <DocsModelPrice model={model} currency={currency} unit={unit} showSource />
          </section>

          <section className="space-y-2">
            <h2 className="text-base font-semibold text-fg">
              {t("docs.capabilities")}
            </h2>
            <div className="flex flex-wrap gap-1.5">
              {model.capabilities.map((cap) => (
                <Badge key={cap} tone="neutral" className="text-[12px]">
                  {tx(cap)}
                </Badge>
              ))}
            </div>
          </section>

          <ModelExampleTabs snippets={buildModelRequestSnippets(baseUrl, {
            id: model.id,
            displayName: model.displayName,
            modality: model.modality,
            input_modalities: model.inputModalities,
            output_modalities: model.outputModalities,
          })} />

          <section className="space-y-2">
            <h2 className="text-base font-semibold text-fg">
              {t("docs.metricsTitle")}
            </h2>
            <div className="rounded-md bg-hover p-4">
              {metric ? (
                <DocsMetricBadges
                  metric={metric}
                  testId="docs-detail-metrics"
                  size="wide"
                />
              ) : (
                <Badge tone="neutral" className="text-[12px]">
                  {t("docs.metricsNoData")}
                </Badge>
              )}
              <p className="m-0 mt-2.5 text-[12px] leading-5 text-fg-3">
                {t("docs.metricsAnonNote")}
              </p>
            </div>
          </section>
        </div>
      ) : null}
    </Drawer>
  );
}
