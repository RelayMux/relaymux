import { useEffect, useState } from "react";
import { PageHeader } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import type { BrandConfig, ThemeMode } from "@/lib/brand";
import { CatalogUnitContext } from "@/lib/display-currency-context";
import { navigateToAnchor, resolveDocsRoute } from "@/lib/router";
import { DocsCatalogSection } from "./DocsCatalogSection";
import { DocsHeader } from "./DocsHeader";
import { DocsModelDrawer } from "./DocsModelDrawer";
import { DocsQuickstartSection } from "./DocsQuickstartSection";
import { DocsStatusSection } from "./DocsStatusSection";
import type { ClientTemplateId } from "./m6-clients";
import { useDocsData } from "./m6-data";
import { StorefrontFooter } from "./StorefrontFooter";
import { StorefrontHome } from "./StorefrontHome";
import type { PriceUnit } from "./m6-types";

export default function DocsApp({ brand, pathname, search, hash, onNavigate }: {
  brand: BrandConfig;
  pathname: string;
  search: string;
  hash: string;
  onNavigate: (path: string, replace?: boolean) => void;
}) {
  const { t } = useI18n();
  const ts = useStorefrontText();
  const route = resolveDocsRoute(pathname);
  const {
    loading, configReady, currency, models, registrationEnabled, portalModules,
    faqItems, gatewayEndpoints, footerLinks, status, announcements, metrics,
  } = useDocsData();
  const [selectedId, setSelectedId] = useState("");
  const [detailId, setDetailId] = useState("");
  const [priceUnit, setPriceUnit] = useState<PriceUnit>("1m");

  useEffect(() => {
    if (route !== "plans-redirect" || !configReady) return;
    onNavigate(portalModules.plans && portalModules.billing ? "/portal/billing" : "/models", true);
  }, [route, configReady, portalModules.plans, portalModules.billing, onNavigate]);

  const anchorReady = hash === "#faq" ? faqItems.length > 0 : hash === "#announcements" ? announcements.length > 0 : true;
  useEffect(() => {
    if (!hash || !anchorReady) return;
    const next = window.requestAnimationFrame(() => navigateToAnchor(hash));
    return () => window.cancelAnimationFrame(next);
  }, [pathname, hash, anchorReady]);

  function openModel(id: string) {
    setSelectedId(id);
    setDetailId(id);
  }

  function openSearchModel(id: string) {
    openModel(id);
    if (route !== "models") onNavigate("/models");
  }

  const params = new URLSearchParams(search);
  function chooseClient(client: ClientTemplateId) {
    params.set("client", client);
    onNavigate(`${pathname}?${params.toString()}${hash}`);
  }

  function syncTheme(theme: ThemeMode) {
    if (!params.has("theme")) return;
    params.set("theme", theme);
    onNavigate(`${pathname}?${params.toString()}${hash}`, true);
  }

  const selectedModel = models.find((model) => model.id === selectedId);
  const detailModel = models.find((model) => model.id === detailId) ?? null;
  const defaultModel = models.find((model) => model.modality === "LLM");
  const activeModel = selectedModel ?? defaultModel ?? models[0] ?? null;

  if (route === "plans-redirect") {
    return <div className="grid min-h-dvh place-items-center bg-bg text-sm text-fg-2" role="status">{t("common.loading")}</div>;
  }

  return (
    <div className="flex min-h-dvh min-w-0 flex-col bg-bg text-fg">
      <DocsHeader brand={brand} route={route} models={models} currency={currency} status={status}
        announcements={announcements} registrationEnabled={registrationEnabled} portalModules={portalModules}
        onNavigate={onNavigate} onOpenModel={openSearchModel} onThemeChange={syncTheme} />
      <main className="mx-auto w-full min-w-0 max-w-[1280px] flex-1 space-y-5 px-4 pb-6 md:space-y-7 md:px-6 [&_[id]]:scroll-mt-28">
        {route === "home" ? (
          <CatalogUnitContext.Provider value={priceUnit}>
            <StorefrontHome brand={brand} models={models} metrics={metrics} status={status} currency={currency}
              loading={loading} faqItems={faqItems} onNavigate={onNavigate} onOpenModel={openModel} />
          </CatalogUnitContext.Provider>
        ) : null}
        {route === "models" ? (
          <>
            <PageHeader className="pt-6" title={t("docs.modelsNav")} />
            <DocsCatalogSection models={models} loading={loading} currency={currency} selectedId={selectedId}
              priceUnit={priceUnit} onUnitChange={setPriceUnit}
              emptyDescription={brand.description} metrics={metrics} onSelectModel={openModel}
              search={search} hash={hash} onNavigate={onNavigate} />
          </>
        ) : null}
        {route === "docs" ? (
          <>
            <PageHeader className="pt-6" title={t("docs.quickstart")} />
            <DocsQuickstartSection brand={brand} activeModel={activeModel} defaultModelId={defaultModel?.id ?? "YOUR_MODEL_ID"}
              client={params.get("client")} operation={params.get("example")} onClientChange={chooseClient} />
          </>
        ) : null}
        {route === "status" ? (
          <>
            <PageHeader className="pt-6" title={ts("sfStatusLatency")} />
            <DocsStatusSection announcements={announcements} baseUrl={brand.apiBaseUrl} endpoints={gatewayEndpoints} />
          </>
        ) : null}
      </main>
      <StorefrontFooter brand={brand} status={status} portalModules={portalModules}
        hasFaq={faqItems.length > 0} footerLinks={footerLinks} onNavigate={onNavigate} onThemeChange={syncTheme} />
      <DocsModelDrawer model={route === "models" || route === "home" ? detailModel : null} metric={detailModel ? metrics[detailModel.id] : undefined}
        currency={currency} unit={priceUnit} baseUrl={brand.apiBaseUrl} onClose={() => setDetailId("")} />
    </div>
  );
}
