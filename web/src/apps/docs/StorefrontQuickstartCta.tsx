import { ArrowRight } from "lucide-react";
import { useState } from "react";
import { CodeBlock, Tabs, TabsContent } from "@/components/ui";
import { buildModelRequestSnippets } from "@/components/ui/model-request-examples";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import type { BrandConfig } from "@/lib/brand";
import { DocsFaqAccordion } from "./DocsFaqAccordion";
import { buildClientTemplates } from "./m6-clients";
import type { DocsFaqItem } from "./m6-types";
import { StorefrontLink } from "./NavDropdown";
import { StorefrontTabsRail } from "./StorefrontModelPreview";

const steps = [
  { title: "sfStepKey", body: "sfStepKeyBody" },
  { title: "sfStepUrl", body: "sfStepUrlBody" },
  { title: "sfStepRequest", body: "sfStepRequestBody" },
] as const;

export function StorefrontQuickstart({ brand, model, onNavigate }: {
  brand: BrandConfig;
  model: string;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const ts = useStorefrontText();
  const [active, setActive] = useState("claude-code");
  const templates = buildClientTemplates(brand.apiBaseUrl, brand.brandName, model);
  const options = [
    { id: "claude-code", label: t("docs.clientClaudeCode"), code: templates.find((entry) => entry.id === "claude-code")?.code },
    { id: "cursor", label: t("docs.clientCursor"), code: templates.find((entry) => entry.id === "cursor")?.code },
    { id: "curl", label: "cURL", code: buildModelRequestSnippets(brand.apiBaseUrl, { id: model, modality: "LLM" }).curl },
  ];
  return (
    <section data-sf-reveal="" data-testid="storefront-quickstart" aria-labelledby="storefront-quickstart-title"
      className="grid min-w-0 items-start gap-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] lg:gap-10">
      <div className="min-w-0 space-y-5">
        <h2 id="storefront-quickstart-title" className="text-3xl font-bold tracking-tight md:text-4xl">{ts("sfQuickstartTitle")}</h2>
        <ol className="space-y-4">
          {steps.map(({ title, body }, index) => (
            <li key={title} className="flex items-start gap-3">
              <span aria-hidden="true" className="grid size-7 shrink-0 place-items-center rounded-full border border-primary-border bg-primary-soft text-xs font-semibold text-primary tabular-nums">
                {index + 1}
              </span>
              <div>
                <h3 className="font-semibold">{ts(title)}</h3>
                <p className="mt-0.5 text-sm leading-relaxed text-fg-2">{ts(body)}</p>
              </div>
            </li>
          ))}
        </ol>
        <StorefrontLink href="/docs" onNavigate={onNavigate} className="inline-flex items-center gap-1.5 rounded text-sm font-semibold text-primary hover:underline">
          {ts("sfFullDocs")}<ArrowRight className="size-4" aria-hidden="true" />
        </StorefrontLink>
      </div>
      <Tabs value={active} onValueChange={setActive} className="min-w-0 overflow-hidden rounded-xl border border-border bg-surface">
        <StorefrontTabsRail value={active} label={ts("sfQuickClients")} options={options} />
        {options.map(({ id, code }) => (
          <TabsContent key={id} value={id} data-testid={`storefront-quickstart-${id}`} className="min-w-0">
            {code ? <CodeBlock code={code} className="rounded-none border-0 [&_pre]:min-h-48 [&_pre]:text-xs sm:[&_pre]:text-sm" /> : null}
          </TabsContent>
        ))}
      </Tabs>
    </section>
  );
}

export function StorefrontClosing({ faqItems, modelCount, onNavigate }: {
  faqItems: DocsFaqItem[];
  modelCount: number;
  onNavigate: (path: string) => void;
}) {
  const { locale } = useI18n();
  const ts = useStorefrontText();
  return (
    <section data-sf-reveal="" data-testid="storefront-closing" aria-labelledby="storefront-closing-title" className="space-y-8">
      {faqItems.length > 0 ? <DocsFaqAccordion items={faqItems} /> : null}
      <div className="sf-card-glow flex flex-wrap items-center justify-between gap-6 rounded-xl border border-border bg-card p-5 sm:p-8 lg:p-10">
        <div className="min-w-0 space-y-2">
          <h2 id="storefront-closing-title" className="text-2xl font-bold tracking-tight md:text-3xl">
            {modelCount > 0 ? ts("sfCtaTitle").replace("{count}", modelCount.toLocaleString(locale)) : ts("sfCtaTitlePending")}
          </h2>
          <p className="text-sm leading-relaxed text-fg-2 sm:text-base">{ts("sfCtaBody")}</p>
        </div>
        <div className="flex flex-wrap gap-2">
          <StorefrontLink href="/portal/keys" onNavigate={onNavigate}
            className="sf-press inline-flex min-h-10 items-center gap-2 rounded-md bg-primary px-4 py-2 text-sm font-semibold text-primary-fg hover:brightness-95">
            {ts("sfGetKey")}<ArrowRight className="size-4" aria-hidden="true" />
          </StorefrontLink>
          <StorefrontLink href="/docs" onNavigate={onNavigate}
            className="inline-flex min-h-10 items-center rounded-md border border-border-strong px-4 py-2 text-sm font-semibold hover:bg-hover">
            {ts("sfExploreDocs")}
          </StorefrontLink>
        </div>
      </div>
    </section>
  );
}
