import { Check, Contrast, Copy } from "lucide-react";
import { useEffect, useState } from "react";
import { Button, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { apiRequest } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { cn } from "@/lib/cn";
import { buildSurfacePath, resolveSubSection } from "@/lib/router";
import { useTheme } from "@/lib/theme";
import { toCatalogRow, type CatalogRow, type PublicModel, type PublicPlan } from "./catalog";
import { DocsCatalogSection } from "./DocsCatalogSection";
import { DocsPlansSection } from "./DocsPlansSection";
import { DocsQuickstartSection } from "./DocsQuickstartSection";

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
  const { toggleTheme } = useTheme();
  const { locale, toggleLocale, t } = useI18n();
  const section = resolveSubSection(pathname, "docs", DOCS_SECTIONS, "catalog");
  const [loading, setLoading] = useState(true);
  const [currency, setCurrency] = useState("");
  const [models, setModels] = useState<CatalogRow[]>([]);
  const [plans, setPlans] = useState<PublicPlan[]>([]);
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
        const rows = (mRes.data ?? []).map((model) => toCatalogRow(model));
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

  const activeModel = models.find((m) => m.id === selectedId) ?? models[0] ?? null;

  function go(nextSection: string) {
    onNavigate(buildSurfacePath("docs", nextSection, "catalog"));
  }

  async function copyText(key: string, value: string) {
    try {
      await navigator.clipboard.writeText(value);
    } catch {
      // Clipboard API may be restricted in headless contexts.
    }
    setCopiedKey(key);
    window.setTimeout(() => setCopiedKey(null), 1500);
  }

  const navItems = [
    { id: "catalog", label: t("docs.modelsNav") },
    { id: "quickstart", label: t("docs.quickstart") },
    { id: "plans", label: t("docs.plansTitle") },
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
                go("catalog");
              }}
              className="flex shrink-0 items-center gap-2 text-[14px] font-semibold tracking-[-0.01em] text-primary"
            >
              <span className="flex h-6 w-6 items-center justify-center rounded-control border border-accent-border bg-accent-subtle text-[12px] font-semibold text-accent tabular-mono">
                {brand.brandName.slice(0, 2).toUpperCase()}
              </span>
              <span className="truncate">{brand.brandName}</span>
            </a>

            <nav className="hidden items-center gap-5 text-[14px] md:flex" aria-label={t("docs.sectionsAria")}>
              {navItems.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => go(item.id)}
                  className={cn(
                    "border-b-2 py-3.5 font-medium cursor-pointer",
                    section === item.id
                      ? "border-accent text-primary"
                      : "border-transparent text-secondary hover:text-primary",
                  )}
                >
                  {item.label}
                </button>
              ))}
              <button
                type="button"
                onClick={() => go("catalog")}
                className="border-b-2 border-transparent py-3.5 text-secondary hover:text-primary cursor-pointer"
              >
                {t("docs.pricingNav")}
              </button>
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
              data-testid="locale-toggle"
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

      <main className="mx-auto max-w-[1400px] space-y-6 px-4 py-6 md:px-6">
        <Panel className="flex flex-col justify-between gap-4 p-5 md:flex-row md:items-end md:p-6">
          <div className="min-w-0">
            <h1 className="text-[24px] font-semibold tracking-[-0.02em] text-primary">
              {t("docs.title")}
            </h1>
            <p className="mt-1.5 max-w-2xl text-[14px] text-secondary">{brand.description}</p>
          </div>
          <div className="flex flex-wrap items-center gap-2.5">
            <span className="text-[12px] font-medium uppercase tracking-[0.06em] text-tertiary">
              {t("docs.baseUrl")}
            </span>
            <div className="inline-flex max-w-full items-center gap-1 rounded-control border border-hairline bg-elevated py-1 pl-3 pr-1">
              <code className="truncate text-[12px] text-primary tabular-mono">
                {brand.apiBaseUrl}
              </code>
              <button
                type="button"
                onClick={() => copyText("baseUrl", brand.apiBaseUrl)}
                aria-label={t("docs.copyBaseUrl")}
                className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-control text-secondary transition-colors hover:bg-panel hover:text-primary cursor-pointer"
              >
                {copiedKey === "baseUrl" ? (
                  <Check className="h-3.5 w-3.5 text-healthy" />
                ) : (
                  <Copy className="h-3.5 w-3.5" />
                )}
              </button>
            </div>
          </div>
        </Panel>

        {section === "quickstart" ? (
          <DocsQuickstartSection brand={brand} activeModel={activeModel} />
        ) : section === "plans" ? (
          <DocsPlansSection
            plans={plans}
            currency={currency}
            onOpenConsole={() => onNavigate("/portal")}
          />
        ) : (
          <DocsCatalogSection
            models={models}
            loading={loading}
            currency={currency}
            selectedId={selectedId}
            emptyDescription={brand.description}
            onSelectModel={setSelectedId}
          />
        )}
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
