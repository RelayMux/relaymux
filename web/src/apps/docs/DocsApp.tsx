import { Check, Contrast, Copy, ExternalLink } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import {
  Badge,
  Button,
  CodeBlock,
  DataTable,
  EmptyState,
  FilterBar,
  Panel,
  PanelHeader,
  SkeletonBar,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { apiRequest, formatMicroAmount } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { useTheme } from "@/lib/theme";
import {
  buildSnippets,
  toCatalogRow,
  type CatalogRow,
  type PublicModel,
  type PublicPlan,
} from "./catalog";

export default function DocsApp({
  brand,
  onNavigate,
}: {
  brand: BrandConfig;
  onNavigate: (path: string) => void;
}) {
  const { toggleTheme } = useTheme();
  const { locale, toggleLocale, t } = useI18n();
  const [loading, setLoading] = useState(true);
  const [currency, setCurrency] = useState("");
  const [models, setModels] = useState<CatalogRow[]>([]);
  const [plans, setPlans] = useState<PublicPlan[]>([]);
  const [modality, setModality] = useState<string>("all");
  const [query, setQuery] = useState("");
  const [selectedId, setSelectedId] = useState("");
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    async function load() {
      setLoading(true);
      try {
        const [mRes, pRes] = await Promise.all([
          apiRequest<{ base_currency?: string; data: PublicModel[] }>("/api/v1/public/models"),
          apiRequest<{ currency?: string; data: PublicPlan[] }>("/api/v1/public/plans"),
        ]);
        if (!active) return;
        const cur = mRes.base_currency || pRes.currency || "";
        setCurrency(cur);
        const rows = (mRes.data ?? []).map((m) => toCatalogRow(m, cur));
        setModels(rows);
        setPlans(pRes.data ?? []);
        if (rows.length > 0) {
          setSelectedId((prev) => (prev && rows.some((r) => r.id === prev) ? prev : rows[0].id));
        }
      } catch {
        if (active) {
          setModels([]);
          setPlans([]);
        }
      } finally {
        if (active) setLoading(false);
      }
    }
    void load();
    return () => {
      active = false;
    };
  }, []);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return models.filter((m) => {
      const matchModality = modality === "all" || m.modality === modality;
      const matchQuery =
        !q ||
        m.id.toLowerCase().includes(q) ||
        m.displayName.toLowerCase().includes(q) ||
        m.endpoint.toLowerCase().includes(q) ||
        m.capabilities.some((c) => c.toLowerCase().includes(q));
      return matchModality && matchQuery;
    });
  }, [models, modality, query]);

  const activeModel =
    models.find((m) => m.id === selectedId) ?? filtered[0] ?? models[0] ?? null;

  const snippets = useMemo(
    () => (activeModel ? buildSnippets(brand.apiBaseUrl, activeModel) : null),
    [brand.apiBaseUrl, activeModel],
  );

  async function copyText(key: string, value: string) {
    try {
      await navigator.clipboard.writeText(value);
    } catch {
      // Clipboard API may be restricted in headless contexts.
    }
    setCopiedKey(key);
    window.setTimeout(() => setCopiedKey(null), 1500);
  }

  const columns: ColumnDef<CatalogRow>[] = [
    {
      key: "id",
      header: "Model ID",
      mono: true,
      cell: (row) => <span className="font-medium text-primary">{row.id}</span>,
    },
    {
      key: "modality",
      header: "Modality",
      cell: (row) => <Badge>{row.modality}</Badge>,
    },
    {
      key: "endpoint",
      header: "Endpoint",
      mono: true,
      cell: (row) => <span className="text-[12px] text-secondary">{row.endpoint}</span>,
    },
    {
      key: "price",
      header: currency ? `Price (${currency})` : "Price (Credits)",
      mono: true,
      align: "right",
      cell: (row) => <span className="whitespace-nowrap">{row.priceLabel}</span>,
    },
    {
      key: "capabilities",
      header: "Capabilities",
      cell: (row) => (
        <div className="flex flex-wrap gap-1">
          {row.capabilities.map((cap) => (
            <Badge key={cap} tone="neutral">
              {cap}
            </Badge>
          ))}
        </div>
      ),
    },
  ];

  return (
    <div className="min-h-screen w-full bg-canvas text-primary">
      <header className="sticky top-0 z-20 border-b border-hairline bg-panel">
        <div className="mx-auto flex h-12 max-w-[1400px] items-center justify-between gap-3 px-4 md:px-6">
          <div className="flex min-w-0 items-center gap-6">
            <a
              href="/docs"
              onClick={(e) => {
                e.preventDefault();
                onNavigate("/docs");
              }}
              className="flex shrink-0 items-center gap-2 text-[14px] font-semibold tracking-[-0.01em] text-primary"
            >
              <span className="flex h-6 w-6 items-center justify-center rounded-control border border-accent-border bg-accent-subtle text-[11px] font-semibold text-accent tabular-mono">
                {brand.brandName.slice(0, 2).toUpperCase()}
              </span>
              <span className="truncate">{brand.brandName}</span>
            </a>

            <nav className="hidden items-center gap-5 text-[13px] md:flex" aria-label="Documentation sections">
              <span className="border-b-2 border-accent py-3.5 font-medium text-primary">
                Models
              </span>
              <a href="#request-inspector" className="text-secondary hover:text-primary">
                Quickstart
              </a>
              {plans.length > 0 ? (
                <a href="#subscription-plans" className="text-secondary hover:text-primary">
                  {t("docs.plansTitle")}
                </a>
              ) : null}
              <a href="#catalog-table" className="text-secondary hover:text-primary">
                Pricing
              </a>
            </nav>
          </div>

          <div className="flex shrink-0 items-center gap-1.5">
            <Button
              size="sm"
              variant="secondary"
              className="hidden sm:inline-flex"
              onClick={() => copyText("llms", `${window.location.origin}/llms.txt`)}
            >
              {copiedKey === "llms" ? (
                <Check className="h-3.5 w-3.5 text-healthy" />
              ) : (
                <Copy className="h-3.5 w-3.5" />
              )}
              <span>{copiedKey === "llms" ? t("common.copied") : t("docs.copyLlms")}</span>
            </Button>
            <Button size="sm" variant="ghost" className="hidden md:inline-flex" asChild>
              <a href="/openapi.json" target="_blank" rel="noreferrer">
                {t("docs.openApi")}
              </a>
            </Button>
            <Button
              size="sm"
              variant="ghost"
              onClick={toggleLocale}
              aria-label={t("common.toggleLanguage")}
              className="tabular-mono"
            >
              {locale === "en" ? "EN" : "ZH"}
            </Button>
            <Button
              size="icon"
              variant="secondary"
              onClick={toggleTheme}
              aria-label={t("common.toggleTheme")}
              data-testid="theme-toggle"
            >
              <Contrast className="h-4 w-4" />
            </Button>
            <Button size="default" variant="primary" onClick={() => onNavigate("/portal")}>
              {t("common.openConsole")}
            </Button>
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-[1400px] space-y-5 px-4 py-6 md:px-6">
        <Panel className="grid grid-cols-1 divide-y divide-hairline overflow-hidden lg:grid-cols-[minmax(0,1fr)_360px] lg:divide-x lg:divide-y-0">
          <div className="flex flex-col justify-between gap-5 p-5 md:p-6">
            <div>
              <h1 className="text-[22px] font-semibold tracking-[-0.02em] text-primary">
                {t("docs.title")}
              </h1>
              <p className="mt-1.5 max-w-2xl text-[14px] text-secondary">{brand.description}</p>
            </div>

            <div className="flex flex-wrap items-center gap-2.5">
              <span className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                {t("docs.baseUrl")}
              </span>
              <div className="inline-flex max-w-full items-center gap-2 rounded-control border border-hairline bg-elevated px-2.5 py-1.5">
                <code className="truncate text-[12px] text-primary tabular-mono">
                  {brand.apiBaseUrl}
                </code>
                <button
                  type="button"
                  onClick={() => copyText("baseUrl", brand.apiBaseUrl)}
                  aria-label="Copy Base URL"
                  className="shrink-0 text-secondary hover:text-primary cursor-pointer"
                >
                  {copiedKey === "baseUrl" ? (
                    <Check className="h-3.5 w-3.5 text-healthy" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                </button>
              </div>
            </div>
          </div>

          <div className="bg-panel p-5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[13px] font-medium text-primary">
                {t("docs.discoveryTitle")}
              </span>
              <span className="text-[11px] text-tertiary tabular-mono">
                {t("docs.discoveryBadge")}
              </span>
            </div>
            <div className="mt-3 divide-y divide-hairline overflow-hidden rounded-control border border-hairline bg-canvas">
              {[
                { path: "/llms.txt", label: "Markdown Spec", href: "/llms.txt" },
                { path: "/openapi.json", label: "OpenAPI 3.1", href: "/openapi.json" },
                { path: "/api/v1/public/models", label: "Live Retail Catalog", href: "/api/v1/public/models" },
              ].map((item) => (
                <div
                  key={item.path}
                  className="flex items-center justify-between gap-2 px-3 py-2 text-[12px]"
                >
                  <div className="min-w-0 truncate">
                    <span className="font-medium text-primary tabular-mono">{item.path}</span>
                    <span className="ml-2 text-tertiary">{item.label}</span>
                  </div>
                  <div className="flex shrink-0 items-center gap-1.5">
                    <a
                      href={item.href}
                      target="_blank"
                      rel="noreferrer"
                      aria-label={`Open ${item.path}`}
                      className="text-tertiary hover:text-primary"
                    >
                      <ExternalLink className="h-3.5 w-3.5" />
                    </a>
                    <button
                      type="button"
                      onClick={() => copyText(item.path, `${window.location.origin}${item.path}`)}
                      aria-label={`Copy ${item.path}`}
                      className="text-tertiary hover:text-primary cursor-pointer"
                    >
                      {copiedKey === item.path ? (
                        <Check className="h-3.5 w-3.5 text-healthy" />
                      ) : (
                        <Copy className="h-3.5 w-3.5" />
                      )}
                    </button>
                  </div>
                </div>
              ))}
            </div>
          </div>
        </Panel>

        <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.45fr)_minmax(0,1fr)]">
          <div id="catalog-table" className="min-w-0 space-y-3">
            <Panel className="p-3.5">
              <FilterBar
                query={query}
                onQueryChange={setQuery}
                placeholder={t("docs.filterModels")}
                activeValue={modality}
                onValueChange={setModality}
                options={[
                  { value: "all", label: t("common.all") },
                  { value: "LLM", label: "LLM" },
                  { value: "Image", label: "Image" },
                  { value: "Video", label: "Video" },
                  { value: "Audio", label: "Audio" },
                ]}
              />
            </Panel>

            {loading ? (
              <Panel className="space-y-3 p-5">
                <SkeletonBar className="h-5 w-1/3" />
                <SkeletonBar className="h-9 w-full" />
                <SkeletonBar className="h-9 w-full" />
              </Panel>
            ) : models.length === 0 ? (
              <EmptyState title={t("docs.emptyCatalog")} description={brand.description} />
            ) : (
              <DataTable
                columns={columns}
                rows={filtered}
                rowKey={(r) => r.id}
                selectedKey={activeModel?.id}
                onRowSelect={(r) => setSelectedId(r.id)}
                emptyMessage="No models match the active filter."
              />
            )}
          </div>

          <Panel id="request-inspector" className="flex min-w-0 flex-col">
            <PanelHeader
              title={
                <div className="flex flex-wrap items-center gap-2">
                  <span>{t("docs.requestInspector")}</span>
                  {activeModel ? (
                    <Badge tone="accent" className="tabular-mono">
                      {activeModel.id}
                    </Badge>
                  ) : null}
                </div>
              }
            />

            {activeModel && snippets ? (
              <div className="space-y-5 p-4">
                <Tabs defaultValue="curl">
                  <TabsList>
                    <TabsTrigger value="curl">cURL</TabsTrigger>
                    <TabsTrigger value="python">Python</TabsTrigger>
                    <TabsTrigger value="typescript">TypeScript</TabsTrigger>
                  </TabsList>
                  <TabsContent value="curl">
                    <CodeBlock
                      code={snippets.curl}
                      copyLabel={t("common.copy")}
                      copiedLabel={t("common.copied")}
                    />
                  </TabsContent>
                  <TabsContent value="python">
                    <CodeBlock
                      code={snippets.python}
                      copyLabel={t("common.copy")}
                      copiedLabel={t("common.copied")}
                    />
                  </TabsContent>
                  <TabsContent value="typescript">
                    <CodeBlock
                      code={snippets.typescript}
                      copyLabel={t("common.copy")}
                      copiedLabel={t("common.copied")}
                    />
                  </TabsContent>
                </Tabs>

                <div>
                  <div className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                    {t("docs.parameterReference")}
                  </div>
                  <div className="mt-2 divide-y divide-hairline border-t border-b border-hairline">
                    {activeModel.params.map((p) => (
                      <div
                        key={p.name}
                        className="flex flex-wrap items-baseline justify-between gap-2 py-2 text-[12px]"
                      >
                        <div className="flex items-center gap-2 tabular-mono">
                          <span className="font-medium text-primary">{p.name}</span>
                          <span className="text-tertiary">{p.type}</span>
                        </div>
                        <span className="text-secondary">{p.desc}</span>
                      </div>
                    ))}
                  </div>
                </div>

                <div id="async-lifecycle">
                  <div className="text-[12px] font-medium text-secondary">
                    {t("docs.asyncLifecycle")}
                  </div>
                  <div className="mt-2 flex flex-wrap items-center gap-2 text-[12px] tabular-mono">
                    <Badge>queued</Badge>
                    <span className="text-tertiary">-&gt;</span>
                    <Badge>in_progress</Badge>
                    <span className="text-tertiary">-&gt;</span>
                    <Badge tone="accent">completed / failed</Badge>
                  </div>
                </div>
              </div>
            ) : (
              <div className="p-5 text-[13px] text-secondary">{t("docs.emptyCatalog")}</div>
            )}
          </Panel>
        </div>

        {plans.length > 0 ? (
          <Panel id="subscription-plans">
            <PanelHeader title={t("docs.plansTitle")} />
            <div className="grid grid-cols-1 gap-4 p-4 md:grid-cols-3">
              {plans.map((plan) => (
                <div
                  key={`${plan.id}-${plan.revision}`}
                  className="flex flex-col justify-between gap-3 rounded-control border border-hairline bg-canvas p-4"
                >
                  <div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-[14px] font-medium text-primary">{plan.name}</span>
                      <Badge tone="accent" className="tabular-mono">
                        {plan.duration_days}d
                      </Badge>
                    </div>
                    <div className="mt-2 text-[20px] font-semibold text-primary tabular-mono">
                      {formatMicroAmount(plan.price_micro, currency)}
                    </div>
                    <div className="mt-2 space-y-1 text-[12px] text-secondary tabular-mono">
                      {plan.quota_5h_micro ? (
                        <div>5h Window: {formatMicroAmount(plan.quota_5h_micro, currency)}</div>
                      ) : null}
                      {plan.quota_7d_micro ? (
                        <div>7d Window: {formatMicroAmount(plan.quota_7d_micro, currency)}</div>
                      ) : null}
                    </div>
                  </div>
                  <Button variant="secondary" size="sm" onClick={() => onNavigate("/portal")}>
                    {t("common.openConsole")}
                  </Button>
                </div>
              ))}
            </div>
          </Panel>
        ) : null}
      </main>

      <footer className="mt-8 border-t border-hairline bg-panel">
        <div className="mx-auto flex max-w-[1400px] flex-wrap items-center justify-between gap-3 px-4 py-4 text-[12px] text-tertiary md:px-6">
          <span>
            {brand.brandName} · {brand.subtitle}
          </span>
          <div className="flex items-center gap-4">
            <button
              type="button"
              onClick={() => onNavigate("/portal")}
              className="text-secondary hover:text-primary cursor-pointer"
            >
              {t("common.portal")}
            </button>
            {!brand.hideAttribution ? (
              <span data-testid="agpl-attribution">{t("common.poweredBy")}</span>
            ) : null}
          </div>
        </div>
      </footer>
    </div>
  );
}
