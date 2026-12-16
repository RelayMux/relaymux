import { Contrast, Menu, Search } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Button, Dialog, DrawerContent, StatusDot } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";
import { cn } from "@/lib/cn";
import { useTheme } from "@/lib/theme";

export interface NavItem {
  id: string;
  label: string;
  icon: ReactNode;
}

export function AppShell({
  brand,
  consoleLabel,
  breadcrumbRoot,
  breadcrumbCurrent,
  navItems,
  activeNavId,
  onSelectNav,
  searchPlaceholder,
  topRightSlot,
  sidebarFooter,
  onNavigateSurface,
  children,
}: {
  brand: BrandConfig;
  consoleLabel: string;
  breadcrumbRoot: string;
  breadcrumbCurrent: string;
  navItems: NavItem[];
  activeNavId: string;
  onSelectNav: (id: string) => void;
  searchPlaceholder?: string;
  topRightSlot?: ReactNode;
  sidebarFooter?: ReactNode;
  onNavigateSurface?: (path: string) => void;
  children: ReactNode;
}) {
  const { toggleTheme } = useTheme();
  const { locale, toggleLocale, t } = useI18n();
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);

  const navList = (
    <nav className="flex flex-col gap-0.5 px-2.5 py-3" aria-label={consoleLabel}>
      {navItems.map((item) => {
        const active = item.id === activeNavId;
        return (
          <button
            key={item.id}
            type="button"
            onClick={() => {
              onSelectNav(item.id);
              setMobileMenuOpen(false);
            }}
            className={cn(
              "flex h-8 w-full items-center gap-2.5 rounded-control border px-2.5 text-left text-[13px] font-medium transition-colors cursor-pointer",
              active
                ? "border-accent-border bg-elevated text-primary"
                : "border-transparent text-secondary hover:bg-elevated hover:text-primary",
            )}
          >
            <span
              className={cn(
                "flex shrink-0 items-center",
                active ? "text-accent" : "text-tertiary",
              )}
            >
              {item.icon}
            </span>
            <span className="truncate">{item.label}</span>
          </button>
        );
      })}
    </nav>
  );

  const footerContent = (
    <div className="border-t border-hairline px-3 py-3">
      {sidebarFooter ?? (
        <div className="flex items-center justify-between rounded-control border border-hairline bg-canvas px-2.5 py-1.5">
          <StatusDot tone="healthy" label={t("common.systemOperational")} className="text-secondary" />
        </div>
      )}
      {!brand.hideAttribution ? (
        <div className="mt-2.5 flex items-center justify-between px-1 text-[11px] text-tertiary">
          <span>{t("common.poweredBy")}</span>
          {onNavigateSurface ? (
            <button
              type="button"
              onClick={() => onNavigateSurface("/docs")}
              className="text-secondary hover:text-primary cursor-pointer"
            >
              {t("common.docs")}
            </button>
          ) : null}
        </div>
      ) : null}
    </div>
  );

  return (
    <div className="flex min-h-screen w-full bg-canvas text-primary">
      {/* Desktop Fixed 220px Sidebar */}
      <aside className="hidden w-[220px] shrink-0 flex-col border-r border-hairline bg-panel md:flex">
        <div className="flex h-12 items-center gap-2.5 border-b border-hairline px-3.5">
          <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-control border border-accent-border bg-accent-subtle text-[12px] font-semibold text-accent tabular-mono">
            {brand.brandName.slice(0, 2).toUpperCase()}
          </div>
          <div className="min-w-0">
            <div className="truncate text-[13px] font-semibold tracking-[-0.01em] text-primary">
              {brand.brandName}
            </div>
            <div className="truncate text-[11px] text-tertiary">{consoleLabel}</div>
          </div>
        </div>
        <div className="flex-1 overflow-y-auto">{navList}</div>
        {footerContent}
      </aside>

      {/* Mobile Navigation Drawer */}
      <Dialog open={mobileMenuOpen} onOpenChange={setMobileMenuOpen}>
        <DrawerContent title={`${brand.brandName} · ${consoleLabel}`}>
          <div className="flex h-full flex-col justify-between">
            {navList}
            {footerContent}
          </div>
        </DrawerContent>
      </Dialog>

      {/* Main Content Area */}
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-20 flex h-12 items-center justify-between gap-2 border-b border-hairline bg-panel px-3 md:px-5">
          <div className="flex min-w-0 items-center gap-2">
            <Button
              variant="ghost"
              size="icon"
              className="md:hidden"
              onClick={() => setMobileMenuOpen(true)}
              aria-label={t("common.menu")}
              data-testid="mobile-menu-trigger"
            >
              <Menu className="h-4 w-4" />
            </Button>
            <div className="flex min-w-0 items-center gap-1.5 text-[13px]">
              <span className="hidden truncate text-tertiary sm:inline">
                {breadcrumbRoot}
              </span>
              <span className="hidden text-tertiary sm:inline">/</span>
              <span className="truncate font-medium text-primary">
                {breadcrumbCurrent}
              </span>
            </div>
          </div>

          {searchPlaceholder ? (
            <div className="hidden h-8 w-72 items-center justify-between gap-2 rounded-control border border-hairline bg-canvas px-2.5 text-[12px] text-tertiary lg:flex">
              <span className="flex min-w-0 items-center gap-2">
                <Search className="h-3.5 w-3.5 shrink-0" />
                <span className="truncate whitespace-nowrap">{searchPlaceholder}</span>
              </span>
              <kbd className="shrink-0 rounded-control border border-hairline bg-panel px-1.5 py-0.5 text-[10px] text-secondary tabular-mono">
                Cmd+K
              </kbd>
            </div>
          ) : null}

          <div className="flex shrink-0 items-center gap-1.5">
            <Button
              variant="ghost"
              size="sm"
              onClick={toggleLocale}
              aria-label={t("common.toggleLanguage")}
              className="tabular-mono"
            >
              {locale === "en" ? "EN" : "ZH"}
            </Button>
            <Button
              variant="secondary"
              size="icon"
              onClick={toggleTheme}
              aria-label={t("common.toggleTheme")}
              data-testid="theme-toggle"
            >
              <Contrast className="h-4 w-4" />
            </Button>
            {topRightSlot}
          </div>
        </header>

        <main className="min-w-0 flex-1">{children}</main>
      </div>
    </div>
  );
}
