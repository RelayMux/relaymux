import { useState } from "react";
import { PageHeader } from "@/components/ui";
import { DocsModelDrawer } from "./DocsModelDrawer";
import { PROTOCOL_TABS } from "./protocols";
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
  const [detailId, setDetailId] = useState("");
  const detailModel = models.find((model) => model.id === detailId) ?? null;

  function openModel(id: string) {
    setSelectedId(id);
    setDetailId(id);
    if (section !== "catalog") onNavigate("/docs");
  }

  const selectedModel = selectedId
    ? models.find((model) => model.id === selectedId) ?? null
    : null;
  const activeModel =
    selectedModel ?? models.find((model) => model.modality === "LLM") ?? models[0] ?? null;
  const defaultModelId =
    models.find((model) => model.modality === "LLM")?.id ?? "YOUR_MODEL_ID";

  return (
    <div className="flex min-h-dvh min-w-0 flex-col bg-bg text-fg">
      <DocsHeader brand={brand} section={section} models={models} onNavigate={onNavigate} onOpenModel={openModel} />

      <main className="mx-auto w-full min-w-0 max-w-[1280px] flex-1 space-y-5 px-4 pb-6 md:space-y-7 md:px-6">
        {section === "catalog" ? <DocsHero brand={brand} loading={loading} modelCount={models.length}
          protocolCount={PROTOCOL_TABS.length} modalityCount={new Set(models.filter((model) => model.modality !== "LLM").map((model) => model.modality)).size}
          onNavigate={onNavigate} /> : (
          <PageHeader className="pt-6" title={t(section === "quickstart" ? "docs.quickstart" : "docs.plansTitle")} />
        )}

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
            onSelectModel={openModel}
          />
        )}

        <DocsFaqAccordion items={faqItems} />
      </main>

      <footer className="mt-8 border-t border-border px-4 py-4 md:px-6">
        <div className="mx-auto flex max-w-[1280px] flex-col gap-2 text-[12px] text-fg-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
            <span className="font-medium text-fg-2">{brand.brandName}</span>
            <span aria-hidden="true">·</span>
            <span className="min-w-0 truncate">{brand.subtitle}</span>
          </div>
          {!brand.hideAttribution ? (
            <span data-testid="agpl-attribution">{t("common.poweredBy")}</span>
          ) : null}
        </div>
      </footer>
      <DocsModelDrawer model={detailModel} metric={detailModel ? metrics[detailModel.id] : undefined}
        currency={currency} baseUrl={brand.apiBaseUrl} onClose={() => setDetailId("")} />
    </div>
  );
}
