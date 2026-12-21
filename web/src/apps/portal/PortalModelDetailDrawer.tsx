import type { ReactNode } from "react";
import { Badge, Drawer } from "@/components/ui";
import { ModelExampleTabs } from "@/components/ui/model-example-tabs";
import { catalogModality } from "@/components/ui/model-catalog-data";
import { buildModelRequestSnippets } from "@/components/ui/model-request-examples";
import { useI18n } from "@/i18n";
import { useMarketText } from "@/i18n/market";
import { useSurfaceText } from "@/i18n/surface";
import { CopyModelIdButton } from "./PortalMarketCopy";
import { MarketHealthDrawer } from "./PortalMarketHealth";
import {
  convertTokenPriceMicro,
  formatPriceMicro,
  parseRetailLines,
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
  const tx = useSurfaceText();
  const mtx = useMarketText();
  const unitLabel = unit === "1K" ? mtx("market.per1K") : mtx("market.per1M");
  const itemLines = model
    ? parseRetailLines(model.retail_spec_json, currency, {
      perCall: tx("surface.retailPerCall"),
      perUnit: tx("surface.retailPerUnit"),
    })
    : [];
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
                {model.id}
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
            <dl className="m-0 rounded-md bg-hover px-3.5 py-1">
              {model.billing_mode === "per_call" ? (
                <DetailRow label={t("portal.price")}>
                  <span className="tabular-mono">
                    {formatPriceMicro(model.fixed_micro, currency)}
                  </span>{" "}
                  <span className="text-fg-2">{t("portal.perCall")}</span>
                </DetailRow>
              ) : null}
              {model.billing_mode === "items" ? (
                itemLines.length > 0 ? (
                  <DetailRow label={mtx("market.billingItemized")}>
                    <span className="flex flex-col gap-0.5">
                      {itemLines.map((line, idx) => (
                        <span
                          key={`${model.id}-detail-item-${idx}`}
                          className="break-all text-[12px] tabular-mono"
                        >
                          {line}
                        </span>
                      ))}
                    </span>
                  </DetailRow>
                ) : (
                  <DetailRow label={t("portal.price")}>{t("portal.tieredItemized")}</DetailRow>
                )
              ) : null}
              {model.billing_mode !== "per_call" && model.billing_mode !== "items" ? (
                <>
                  <DetailRow label={`${mtx("market.inputPrice")} · ${unitLabel}`} mono>
                    {formatPriceMicro(
                      convertTokenPriceMicro(model.input_micro_per_1m, unit),
                      currency,
                    )}
                  </DetailRow>
                  <DetailRow label={`${mtx("market.outputPrice")} · ${unitLabel}`} mono>
                    {formatPriceMicro(
                      convertTokenPriceMicro(model.output_micro_per_1m, unit),
                      currency,
                    )}
                  </DetailRow>
                </>
              ) : null}
            </dl>
          </section>

          <ModelExampleTabs snippets={buildModelRequestSnippets(baseUrl, { id: model.id, modality: catalogModality(model.modality) })} />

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
