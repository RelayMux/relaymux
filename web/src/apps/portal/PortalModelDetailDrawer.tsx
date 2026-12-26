import type { ReactNode } from "react";
import { Badge, Drawer, ModelVendorIcon } from "@/components/ui";
import { ModelExampleTabs } from "@/components/ui/model-example-tabs";
import { catalogModality } from "@/components/ui/model-catalog-data";
import { buildModelRequestSnippets } from "@/components/ui/model-request-examples";
import { useI18n } from "@/i18n";
import { useMarketText } from "@/i18n/market";
import { CopyModelIdButton } from "./PortalMarketCopy";
import { MarketPrice } from "./PortalMarketPrice";
import { MarketHealthDrawer } from "./PortalMarketHealth";
import {
  modalityLabel,
  type MarketModelMetric,
  type PriceUnit,
} from "./PortalMarketUtils";
import type { PortalModelItem } from "./types";

function DetailRow({
  label,
  children,
  mono = false,
}: {
  label: string;
  children: ReactNode;
  mono?: boolean;
}) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-border py-2 last:border-b-0">
      <dt className="shrink-0 text-[12px] text-fg-2">{label}</dt>
      <dd
        className={
          mono
            ? "min-w-0 break-all text-right text-[14px] text-fg tabular-mono"
            : "min-w-0 break-words text-right text-[14px] text-fg"
        }
      >
        {children}
      </dd>
    </div>
  );
}

export function PortalModelDetailDrawer({
  model,
  metric,
  currency,
  baseUrl,
  unit,
  tierName,
  onClose,
}: {
  model: PortalModelItem | null;
  metric?: MarketModelMetric;
  currency: string;
  baseUrl: string;
  unit: PriceUnit;
  tierName: string;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const mtx = useMarketText();
  const billingLabel = !model
    ? ""
    : model.billing_mode === "per_call"
      ? mtx("market.billingPerCall")
      : model.billing_mode === "items"
        ? mtx("market.billingItemized")
        : mtx("market.billingToken");

  return (
    <Drawer
      open={Boolean(model)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={model ? model.display_name || model.id : mtx("market.details")}
      subtitle={model ? mtx("market.detailSubtitle") : undefined}
    >
      {model ? (
        <div data-testid="portal-model-detail-drawer" className="space-y-5">
          <section>
            <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
              <h3 className="text-[14px] font-semibold text-fg">
                {mtx("market.modelInfoTitle")}
              </h3>
              <CopyModelIdButton modelId={model.id} testId="portal-model-detail-copy" />
            </div>
            <dl className="m-0 rounded-md bg-hover px-3.5 py-1">
              <DetailRow label={t("common.modelId")} mono>
                <span className="inline-flex max-w-full items-center justify-end gap-1.5">
                  <ModelVendorIcon modelId={model.id} series={model.series} displayName={model.display_name} size="sm" />
                  <span className="min-w-0 break-all">{model.id}</span>
                </span>
              </DetailRow>
              <DetailRow label={t("portal.displayName")}>
                {model.display_name || model.id}
              </DetailRow>
              <DetailRow label={t("portal.modality")}>
                <Badge className="text-[12px]">{modalityLabel(model.modality, mtx)}</Badge>
              </DetailRow>
              <DetailRow label={t("portal.availability")}>
                <Badge tone={model.available ? "healthy" : "warning"} className="text-[12px]">
                  {model.available ? t("portal.available") : t("portal.restricted")}
                </Badge>
              </DetailRow>
              {tierName ? (
                <DetailRow label={t("portal.tierLabel")}>
                  <Badge tone="accent" className="text-[12px]">
                    {tierName}
                  </Badge>
                </DetailRow>
              ) : null}
              <DetailRow label={mtx("market.billingMode")}>{billingLabel}</DetailRow>
            </dl>
          </section>

          <section>
            <h3 className="mb-2 text-[14px] font-semibold text-fg">
              {mtx("market.pricingTitle")}
            </h3>
            <MarketPrice model={model} currency={currency} unit={unit} align="left" showSource />
          </section>

          <ModelExampleTabs snippets={buildModelRequestSnippets(baseUrl, {
            id: model.id,
            display_name: model.display_name,
            modality: catalogModality(model.modality),
            input_modalities: model.input_modalities,
            output_modalities: model.output_modalities,
          })} />

          <section>
            <h3 className="mb-1 text-[14px] font-semibold text-fg">
              {mtx("market.metricsTitle")}
            </h3>
            <p className="mb-3 text-[12px] text-fg-2">{mtx("market.metricsSubtitle")}</p>
            <MarketHealthDrawer metric={metric} modelId={model.id} />
          </section>
        </div>
      ) : null}
    </Drawer>
  );
}
