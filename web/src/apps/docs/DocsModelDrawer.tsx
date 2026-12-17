import { Check, Copy } from "lucide-react";
import type { ReactNode } from "react";
import { Badge, Button, Drawer } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { formatMicroAmount } from "@/lib/api";
import { parseRetailSpec } from "@/lib/retail-spec";
import type { CatalogRow } from "./catalog";
import { useCopyFeedback } from "./m6-copy";
import { DocsMetricBadges } from "./DocsMetricBadges";
import { formatTokenPrice } from "./m6-pricing";
import type { PublicModelMetric } from "./m6-types";

export function DocsModelDrawer({
  model,
  metric,
  currency,
  onClose,
}: {
  model: CatalogRow | null;
  metric?: PublicModelMetric;
  currency: string;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const { copiedKey, copyText } = useCopyFeedback();
  const copied = model ? copiedKey === `drawer-${model.id}` : false;
  const details = model
    ? parseRetailSpec(model.retailSpecJson, currency, {
        perCall: tx("surface.retailPerCall"),
        perUnit: tx("surface.retailPerUnit"),
      })
    : [];

  function field(label: string, value: ReactNode) {
    return (
      <div className="flex flex-wrap items-baseline justify-between gap-2 border-b border-hairline py-2.5 text-[14px]">
        <span className="text-[12px] font-medium uppercase tracking-[0.06em] text-tertiary">
          {label}
        </span>
        <span className="min-w-0 text-right text-primary">{value}</span>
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
            ? `${model.displayName} · ${model.modality}`
            : model.modality
          : undefined
      }
    >
      {model ? (
        <div data-testid="docs-model-drawer" className="space-y-6">
          <p className="text-[14px] text-secondary">{t("docs.modelDetailsSubtitle")}</p>

          <div>
            <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-tertiary">
              {t("common.modelId")}
            </div>
            <div className="mt-2 flex flex-wrap items-center gap-2">
              <code className="break-all rounded-control border border-hairline bg-code px-2.5 py-1 text-[12px] text-primary tabular-mono">
                {model.id}
              </code>
              <Button
                size="sm"
                variant="secondary"
                onClick={() => void copyText(`drawer-${model.id}`, model.id)}
                aria-label={`${copied ? t("common.copied") : t("docs.copyModelId")} ${model.id}`}
              >
                {copied ? (
                  <Check className="h-3.5 w-3.5 text-healthy" />
                ) : (
                  <Copy className="h-3.5 w-3.5" />
                )}
                <span>{copied ? t("common.copied") : t("docs.copyModelId")}</span>
              </Button>
            </div>
          </div>

          <div>
            {field(t("common.modality"), <Badge className="text-[12px]">{model.modality}</Badge>)}
            {field(
              t("docs.endpoint"),
              <span className="break-all text-[12px] text-secondary tabular-mono">
                {model.endpoint}
              </span>,
            )}
          </div>

          <section className="space-y-2">
            <h3 className="text-[16px] font-semibold text-primary">{t("docs.pricing")}</h3>
            {model.billingMode === "per_call" ? (
              <div className="rounded-control border border-hairline bg-canvas p-4 text-[14px]">
                <span className="tabular-mono">{formatMicroAmount(model.fixedMicro, currency)}</span>{" "}
                <span className="text-secondary">{t("portal.perCall")}</span>
              </div>
            ) : details.length > 0 ? (
              <div className="space-y-1.5 rounded-control border border-hairline bg-canvas p-4">
                {details.map((line, idx) => (
                  <div key={idx} className="text-[12px] text-primary tabular-mono">
                    {line}
                  </div>
                ))}
              </div>
            ) : (
              <div className="space-y-2 rounded-control border border-hairline bg-canvas p-4 text-[14px]">
                {(
                  [
                    [t("docs.pricingInput"), model.inputMicroPer1m],
                    [t("docs.pricingOutput"), model.outputMicroPer1m],
                  ] as const
                ).map(([label, micro]) => (
                  <div key={label} className="flex flex-wrap items-baseline justify-between gap-2">
                    <span className="text-secondary">{label}</span>
                    <span className="tabular-mono text-primary">
                      {formatTokenPrice(micro, currency, "1m")}{" "}
                      <span className="text-tertiary">/</span>{" "}
                      {t("portal.per1m")}{" "}
                      <span className="text-tertiary">·</span>{" "}
                      {formatTokenPrice(micro, currency, "1k")}{" "}
                      <span className="text-tertiary">/</span>{" "}
                      {t("docs.per1k")}
                    </span>
                  </div>
                ))}
              </div>
            )}
          </section>

          <section className="space-y-2">
            <h3 className="text-[16px] font-semibold text-primary">{t("docs.capabilities")}</h3>
            <div className="flex flex-wrap gap-1.5">
              {model.capabilities.map((cap) => (
                <Badge key={cap} tone="neutral" className="text-[12px]">
                  {tx(cap)}
                </Badge>
              ))}
            </div>
          </section>

          <section className="space-y-2">
            <h3 className="text-[16px] font-semibold text-primary">{t("docs.metricsTitle")}</h3>
            <div className="rounded-control border border-hairline bg-canvas p-4">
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
              <p className="mt-2.5 text-[12px] text-tertiary">{t("docs.metricsAnonNote")}</p>
            </div>
          </section>
        </div>
      ) : null}
    </Drawer>
  );
}
