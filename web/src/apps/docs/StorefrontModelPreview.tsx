import { ArrowRight, ChevronRight } from "lucide-react";
import { useContext, useLayoutEffect, useRef, useState, type CSSProperties } from "react";
import { Badge, ModelVendorIcon, SkeletonBar, Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui";
import { catalogModalities } from "@/components/ui/model-catalog-data";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import { CatalogUnitContext } from "@/lib/display-currency-context";
import { MODALITY_LABELS, type CatalogRow, type Modality } from "./catalog";
import { DocsMetricBadges } from "./DocsMetricBadges";
import { DocsModelPrice } from "./DocsModelPrice";
import type { PublicModelMetric } from "./m6-types";
import { StorefrontLink } from "./NavDropdown";

export function StorefrontTabsRail({ value, label, options }: {
  value: string;
  label: string;
  options: readonly { id: string; label: string; count?: number }[];
}) {
  const rail = useRef<HTMLDivElement>(null);
  const line = useRef<HTMLSpanElement>(null);

  useLayoutEffect(() => {
    const container = rail.current;
    const indicator = line.current;
    if (!container || !indicator) return;
    const active = container.querySelector<HTMLButtonElement>("[aria-selected='true']");
    const scroll = container.parentElement;
    if (!active || !scroll) return;
    let frame = 0;
    function position() {
      if (!container || !indicator || !active) return;
      const box = active.getBoundingClientRect();
      indicator.style.setProperty("--sf-tab-x", `${box.left - container.getBoundingClientRect().left}px`);
      indicator.style.setProperty("--sf-tab-width", String(box.width));
    }
    position();
    frame = window.requestAnimationFrame(() => { indicator.dataset.ready = ""; });
    const tab = active.getBoundingClientRect();
    const viewport = scroll.getBoundingClientRect();
    if (tab.left < viewport.left) scroll.scrollLeft += tab.left - viewport.left;
    if (tab.right > viewport.right) scroll.scrollLeft += tab.right - viewport.right;
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(position);
    observer?.observe(container);
    for (const trigger of container.querySelectorAll("button")) observer?.observe(trigger);
    if (!observer) window.addEventListener("resize", position);
    return () => {
      window.cancelAnimationFrame(frame);
      observer?.disconnect();
      if (!observer) window.removeEventListener("resize", position);
    };
  }, [value, options.length]);

  return (
    <div className="min-w-0 overflow-x-auto border-b border-border">
      <div ref={rail} className="relative w-max min-w-full">
        <TabsList aria-label={label} className="overflow-visible border-0">
          {options.map((option) => (
            <TabsTrigger key={option.id} value={option.id} count={option.count}
              className="data-[state=active]:border-transparent">
              {option.label}
            </TabsTrigger>
          ))}
        </TabsList>
        <span ref={line} className="sf-tab-line" aria-hidden="true" />
      </div>
    </div>
  );
}

export function StorefrontModelPreview({ models, metrics, currency, loading, onNavigate, onOpenModel }: {
  models: CatalogRow[];
  metrics: Record<string, PublicModelMetric>;
  currency: string;
  loading: boolean;
  onNavigate: (path: string) => void;
  onOpenModel: (id: string) => void;
}) {
  const priceUnit = useContext(CatalogUnitContext);
  const { t } = useI18n();
  const ts = useStorefrontText();
  const [chosen, setChosen] = useState<Modality>("LLM");
  const groups = new Map<Modality, CatalogRow[]>();
  for (const model of models) {
    const group = groups.get(model.modality);
    if (group) group.push(model);
    else groups.set(model.modality, [model]);
  }
  const options = catalogModalities.flatMap((id) => {
    const count = groups.get(id)?.length;
    if (!count) return [];
    const label = id === "LLM" ? ts("sfTextReasoning") : id === "Audio" ? ts("sfAudioSpeech") : t(MODALITY_LABELS[id]);
    return [{ id, count, label }];
  });
  const active = options.find(({ id }) => chosen === id)?.id ?? options[0]?.id;

  return (
    <section data-sf-reveal="" data-testid="storefront-model-preview" aria-labelledby="storefront-model-preview-title" className="space-y-5">
      <div className="flex flex-wrap items-baseline justify-between gap-3">
        <h2 id="storefront-model-preview-title" className="text-3xl font-bold tracking-tight md:text-4xl">{ts("sfPreviewTitle")}</h2>
        <StorefrontLink href="/models" onNavigate={onNavigate} className="inline-flex items-center gap-1.5 rounded text-sm font-semibold text-primary hover:underline">
          {ts("sfDiscoverModels")}<ArrowRight className="size-4" aria-hidden="true" />
        </StorefrontLink>
      </div>
      {loading ? (
        <div role="status" aria-label={t("common.loading")} className="grid gap-3 md:grid-cols-2 lg:grid-cols-3">
          {Array.from({ length: 6 }, (_, index) => <SkeletonBar key={index} className="h-32 rounded-xl" />)}
        </div>
      ) : active ? (
        <Tabs value={active} onValueChange={(id) => {
          const option = options.find((item) => item.id === id);
          if (option) setChosen(option.id);
        }}>
          <StorefrontTabsRail value={active} label={ts("sfPreviewModalities")} options={options} />
          <TabsContent value={active} className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-2 lg:grid-cols-3">
            {(groups.get(active) ?? []).slice(0, 6).map((model, index) => (
              <article key={model.id} data-testid={`storefront-preview-model-${model.id}`} data-sf-reveal-step=""
                style={{ "--sf-order": index } as CSSProperties}
                className="sf-card-glow flex min-w-0 flex-col gap-3 rounded-xl border border-border bg-card p-4">
                <div className="flex min-w-0 items-start gap-2.5">
                  <ModelVendorIcon modelId={model.id} series={model.catalog.series} displayName={model.displayName} size="md" className="mt-0.5" />
                  <Badge tone="accent" className="max-w-24 shrink-0"><span className="truncate">{model.catalog.series}</span></Badge>
                  <div className="min-w-0 flex-1">
                    <h3 className="break-words font-semibold leading-tight">
                      <button type="button" aria-haspopup="dialog" onClick={() => onOpenModel(model.id)}
                        className="cursor-pointer text-left after:absolute after:inset-0 after:rounded-xl">
                        {model.displayName}
                      </button>
                    </h3>
                    {model.id !== model.displayName ? <div className="mt-1 break-all text-xs text-fg-3 tabular-mono">{model.id}</div> : null}
                  </div>
                  <ChevronRight className="size-4 shrink-0 text-fg-3" aria-hidden="true" />
                </div>
                <div className="min-w-0 overflow-hidden text-sm text-fg-2" aria-label={t("docs.price")}>
                  <DocsModelPrice model={model} currency={currency} unit={priceUnit} />
                </div>
                <div className="mt-auto min-h-5">
                  {metrics[model.id] ? <DocsMetricBadges metric={metrics[model.id]} /> :
                    <span className="text-xs text-fg-3">{t("docs.metricsNoData")}</span>}
                </div>
              </article>
            ))}
          </TabsContent>
        </Tabs>
      ) : (
        <p role="status" className="rounded-xl border border-border bg-card p-5 text-fg-2">{ts("sfPreviewEmpty")}</p>
      )}
    </section>
  );
}
