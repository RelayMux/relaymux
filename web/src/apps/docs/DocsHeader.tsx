import { Contrast } from "lucide-react";
import { Button } from "@/components/ui";
import { DocsHeaderBar, DocsMenu } from "@/components/ui/docs-layout";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";
import { useTheme } from "@/lib/theme";

export type DocsSectionId = "catalog" | "quickstart" | "plans";

const DOCS_SECTION_ROUTES: Record<DocsSectionId, string> = {
  catalog: "/docs",
  quickstart: "/docs/quickstart",
  plans: "/docs/plans",
};

export function DocsHeader({
  brand,
  section,
  onNavigate,
}: {
  brand: BrandConfig;
  section: DocsSectionId;
  onNavigate: (path: string) => void;
}) {
  const { locale, toggleLocale, t } = useI18n();
  const { toggleTheme } = useTheme();

  const navItems = [
    { key: "catalog", label: t("docs.modelsNav"), href: DOCS_SECTION_ROUTES.catalog },
    { key: "quickstart", label: t("docs.quickstart"), href: DOCS_SECTION_ROUTES.quickstart },
    { key: "plans", label: t("docs.plansTitle"), href: DOCS_SECTION_ROUTES.plans },
  ];

  function goSection(key: string) {
    const next = DOCS_SECTION_ROUTES[key as DocsSectionId];
    if (next) onNavigate(next);
  }

  return (
    <DocsHeaderBar>
      <div className="mx-auto flex max-w-[1280px] flex-wrap items-center">
        <a
          href={DOCS_SECTION_ROUTES.catalog}
          onClick={(event) => {
            if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
            event.preventDefault();
            onNavigate(DOCS_SECTION_ROUTES.catalog);
          }}
          className="flex h-14 min-w-0 flex-1 items-center gap-2 px-4 text-[14px] font-semibold text-arco-text-1 md:flex-none md:px-6"
        >
          <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-arco-medium bg-arco-primary-6 text-[12px] font-semibold text-arco-white tabular-mono">
            {brand.brandName.slice(0, 2).toUpperCase()}
          </span>
          <span className="max-w-[150px] truncate">{brand.brandName}</span>
        </a>

        <div className="order-3 w-full min-w-0 border-t border-arco-border-2 md:order-none md:w-auto md:flex-1 md:border-t-0">
          <DocsMenu
            items={navItems}
            activeKey={section}
            ariaLabel={t("docs.sectionsAria")}
            onSelect={goSection}
          />
        </div>

        <div className="ml-auto flex shrink-0 items-center gap-1.5 px-4 md:px-6">
          <Button
            size="default"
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
            variant="ghost"
            onClick={toggleTheme}
            aria-label={t("common.toggleTheme")}
            data-testid="theme-toggle"
          >
            <Contrast className="h-4 w-4" />
          </Button>
          <Button
            size="default"
            variant="primary"
            onClick={() => onNavigate("/portal")}
          >
            {t("common.openConsole")}
          </Button>
        </div>
      </div>
    </DocsHeaderBar>
  );
}
