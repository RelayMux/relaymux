import { useState } from "react";
import { DocsContent, DocsFooter, DocsLayout } from "@/components/ui/docs-layout";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";
import { resolveSubSection } from "@/lib/router";
import { DocsCatalogSection } from "./DocsCatalogSection";
import { DocsFaqAccordion } from "./DocsFaqAccordion";
import { DocsHeader, type DocsSectionId } from "./DocsHeader";
import { DocsHero } from "./DocsHero";
import { DocsPlansSection } from "./DocsPlansSection";
import { DocsQuickstartSection } from "./DocsQuickstartSection";
import { useDocsData } from "./m6-data";

const DOCS_SECTIONS = ["catalog", "quickstart", "plans"] as const;

export default function DocsApp({
  brand,
  pathname,
  onNavigate,
}: {
  brand: BrandConfig;
  pathname: string;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const section = resolveSubSection(
    pathname,
    "docs",
    DOCS_SECTIONS,
    "catalog",
  ) as DocsSectionId;
  const { loading, currency, models, plans, faqItems, gatewayEndpoints, metrics } =
    useDocsData();
  const [selectedId, setSelectedId] = useState("");

  const selectedModel = selectedId
    ? models.find((model) => model.id === selectedId) ?? null
    : null;
  const activeModel =
    selectedModel ?? models.find((model) => model.modality === "LLM") ?? models[0] ?? null;
  const defaultModelId =
    models.find((model) => model.modality === "LLM")?.id ?? "YOUR_MODEL_ID";

  return (
    <DocsLayout>
      <DocsHeader brand={brand} section={section} onNavigate={onNavigate} />

      <DocsContent className="space-y-4 md:space-y-6">
        <DocsHero brand={brand} />

        {section === "quickstart" ? (
          <DocsQuickstartSection
            brand={brand}
            activeModel={activeModel}
            defaultModelId={defaultModelId}
            gatewayEndpoints={gatewayEndpoints}
          />
        ) : section === "plans" ? (
          <DocsPlansSection plans={plans} currency={currency} />
        ) : (
          <DocsCatalogSection
            models={models}
            loading={loading}
            currency={currency}
            selectedId={selectedId}
            emptyDescription={brand.description}
            metrics={metrics}
            onSelectModel={setSelectedId}
          />
        )}

        <DocsFaqAccordion items={faqItems} />
      </DocsContent>

      <DocsFooter>
        <div className="mx-auto flex max-w-[1280px] flex-col gap-2 text-[12px] text-arco-text-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
            <span className="font-medium text-arco-text-2">{brand.brandName}</span>
            <span aria-hidden="true">·</span>
            <span className="min-w-0 truncate">{brand.subtitle}</span>
          </div>
          {!brand.hideAttribution ? (
            <span data-testid="agpl-attribution">{t("common.poweredBy")}</span>
          ) : null}
        </div>
      </DocsFooter>
    </DocsLayout>
  );
}
