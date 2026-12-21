import { ArrowRight } from "lucide-react";
import { Badge, StatusDot } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import type { BrandConfig } from "@/lib/brand";
import { useScrollReveal } from "@/lib/use-scroll-reveal";
import type { CatalogRow } from "./catalog";
import { HeroConstellation } from "./HeroConstellation";
import { statusAppearance } from "./m6-data";
import type { DocsFaqItem, DocsPublicStatus, PublicModelMetric } from "./m6-types";
import { StorefrontLink } from "./NavDropdown";
import { PROTOCOL_TABS } from "./protocols";
import { StorefrontCapabilities } from "./StorefrontCapabilities";
import { StorefrontEcosystemBar } from "./StorefrontEcosystemBar";
import { StorefrontModelPreview } from "./StorefrontModelPreview";
import { StorefrontClosing, StorefrontQuickstart } from "./StorefrontQuickstartCta";
import { UseYourAgentPopover } from "./UseYourAgentPopover";

export function StorefrontHome({ brand, models, metrics, status, currency, loading, faqItems, onNavigate, onOpenModel }: {
  brand: BrandConfig;
  models: CatalogRow[];
  metrics: Record<string, PublicModelMetric>;
  status: DocsPublicStatus | null;
  currency: string;
  loading: boolean;
  faqItems: DocsFaqItem[];
  onNavigate: (path: string) => void;
  onOpenModel: (id: string) => void;
}) {
  const { t, locale } = useI18n();
  const ts = useStorefrontText();
  const root = useScrollReveal();
  const state = statusAppearance(status);
  const unavailable = new Set(status?.models?.filter((model) => !model.available).map(({ id }) => id));
  const textModel = models.find((model) => model.modality === "LLM" && !unavailable.has(model.id))?.id ?? "YOUR_MODEL_ID";
  const videoModel = models.find((model) => model.modality === "Video" && !unavailable.has(model.id))?.id ?? "YOUR_VIDEO_MODEL";
  const metricsSummary = [
    { label: ts("sfModels"), value: loading ? null : models.length },
    { label: t("catalog.protocolCount"), value: PROTOCOL_TABS.filter(({ id }) => id !== "multimodal").length },
    { label: ts("sfModalities"), value: loading ? null : new Set(models.map(({ modality }) => modality)).size },
  ];

  return (
    <div ref={root} data-testid="storefront-home" className="min-w-0 space-y-10 py-4 md:space-y-14 md:py-8 lg:space-y-16">
      <section data-testid="storefront-hero" aria-labelledby="storefront-hero-title"
        className="grid min-w-0 items-center gap-6 py-5 md:grid-cols-[minmax(0,1fr)_minmax(0,1.05fr)] md:gap-4 md:py-9 lg:py-12">
        <div className="min-w-0">
          <StorefrontLink href="/status" onNavigate={onNavigate} className="inline-flex rounded-full">
            <Badge tone={state.tone} className="px-2.5 py-1"><StatusDot tone={state.tone} label={ts(state.label)} /></Badge>
          </StorefrontLink>
          <h1 id="storefront-hero-title" className="mt-4 text-5xl leading-[1.02] font-bold tracking-(--tracking-display) lg:text-[64px]">
            <span className="block">{ts("sfHomeHeadline")}</span>
            <span className="block text-primary">{ts("sfHomeHeadlineAccent")}</span>
          </h1>
          <p className="mt-5 max-w-xl text-base leading-relaxed break-words text-fg-2 lg:text-lg">{brand.description}</p>
          <div className="mt-6 flex flex-wrap items-center gap-2.5">
            <StorefrontLink href="/portal/keys" onNavigate={onNavigate}
              className="sf-press inline-flex min-h-10 items-center gap-2 rounded-md bg-primary px-4 py-2 text-sm font-semibold text-primary-fg hover:brightness-95">
              {ts("sfGetKey")}<ArrowRight className="size-4" aria-hidden="true" />
            </StorefrontLink>
            <UseYourAgentPopover baseUrl={brand.apiBaseUrl} />
          </div>
          <dl className="mt-7 grid max-w-md grid-cols-3 gap-3 border-t border-border pt-4 lg:mt-9">
            {metricsSummary.map(({ label, value }) => (
              <div className="flex min-w-0 flex-col-reverse gap-1" key={label}>
                <dt className="text-xs break-words text-fg-2 sm:text-sm">{label}</dt>
                <dd className="text-2xl leading-none font-semibold tabular-nums">{value?.toLocaleString(locale) ?? "—"}</dd>
              </div>
            ))}
          </dl>
        </div>
        <HeroConstellation brand={brand} />
      </section>
      <StorefrontEcosystemBar onNavigate={onNavigate} />
      <StorefrontModelPreview models={models} metrics={metrics} currency={currency} loading={loading}
        onNavigate={onNavigate} onOpenModel={onOpenModel} />
      <StorefrontCapabilities baseUrl={brand.apiBaseUrl} textModel={textModel} videoModel={videoModel} />
      <StorefrontQuickstart brand={brand} model={textModel} onNavigate={onNavigate} />
      <StorefrontClosing faqItems={faqItems} modelCount={models.length} onNavigate={onNavigate} />
    </div>
  );
}
