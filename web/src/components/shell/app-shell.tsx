import { Contrast, Menu, Search } from "lucide-react";
import { Fragment, useEffect, useState, type ReactNode } from "react";
import {
  Button,
  CommandPalette,
  Dialog,
  DrawerContent,
  StatusDot,
  type CommandPaletteItem,
  type SignalTone,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";
import { cn } from "@/lib/cn";
import { useTheme } from "@/lib/theme";

export interface NavItem {
  id: string;
  label: string;
  icon: ReactNode;
  group?: string;
}

interface HealthState {
  ok: boolean;
  database?: string;
  offline?: boolean;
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
  commandItems = [],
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
  commandItems?: CommandPaletteItem[];
  children: ReactNode;
}) {
  const { toggleTheme } = useTheme();
  const { locale, toggleLocale, t } = useI18n();
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [health, setHealth] = useState<HealthState | null>(null);

  useEffect(() => {
    let active = true;
    async function pollHealth() {
      try {
        const res = await fetch("/health", { cache: "no-store" });
        let data: { status?: string; database?: string } | null = null;
        try {
          data = (await res.json()) as { status?: string; database?: string };
        } catch {
          data = null;
        }
        if (!active) return;
        if (res.ok && data?.status === "ok") {
          setHealth({ ok: true, database: data.database });
        } else {
          setHealth({ ok: false, database: data?.database, offline: false });
        }
      } catch {
        if (active) setHealth({ ok: false, offline: true });
      }
    }
    void pollHealth();
    const timer = window.setInterval(() => {
      void pollHealth();
    }, 60_000);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, []);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setPaletteOpen((prev) => !prev);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  const healthTone: SignalTone = !health
    ? "neutral"
    : health.ok
      ? "healthy"
      : health.offline
        ? "danger"
        : "warning";
  const healthLabel = !health
    ? t("common.healthChecking")
    : health.ok
      ? t("common.systemOperational")
      : health.offline
        ? t("common.systemOffline")
        : t("common.systemDegraded");

  const navList = (
    <nav className="flex flex-col gap-0.5 px-2.5 py-3" aria-label={consoleLabel}>
      {navItems.map((item, idx) => {
        const active = item.id === activeNavId;
        const showGroup = Boolean(item.group) && item.group !== navItems[idx - 1]?.group;
        return (
          <Fragment key={item.id}>
            {showGroup ? (
              <div className="px-2.5 pt-3 pb-1 text-[10px] font-medium uppercase tracking-[0.08em] text-tertiary">
                {item.group}
              </div>
            ) : null}
            <button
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
          </Fragment>
        );
      })}
    </nav>
  );

  const footerContent = (
    <div className="border-t border-hairline px-3 py-3">
      <div
        data-testid="shell-health-status"
        title={health?.database ? `database: ${health.database}` : undefined}
        className="flex items-center justify-between rounded-control border border-hairline bg-canvas px-2.5 py-1.5"
      >
        <StatusDot tone={healthTone} label={healthLabel} className="text-secondary" />
      </div>
      {sidebarFooter ? <div className="mt-2">{sidebarFooter}</div> : null}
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

          <button
            type="button"
            data-testid="command-palette-trigger"
            onClick={() => setPaletteOpen(true)}
            aria-label={searchPlaceholder ?? t("common.searchPlaceholder")}
            className="flex h-8 shrink-0 items-center justify-between gap-2 rounded-control border border-hairline bg-canvas px-2 text-[12px] text-tertiary transition-colors hover:border-strong hover:text-primary cursor-pointer lg:w-72 lg:px-2.5"
          >
            <span className="flex min-w-0 items-center gap-2">
              <Search className="h-3.5 w-3.5 shrink-0" />
              <span className="hidden truncate whitespace-nowrap lg:inline">
                {searchPlaceholder ?? t("common.searchPlaceholder")}
              </span>
            </span>
            <kbd className="hidden shrink-0 rounded-control border border-hairline bg-panel px-1.5 py-0.5 text-[10px] text-secondary tabular-mono sm:inline">
              Cmd+K
            </kbd>
          </button>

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

      <CommandPalette
        open={paletteOpen}
        onOpenChange={setPaletteOpen}
        items={commandItems}
        placeholder={searchPlaceholder ?? t("common.searchPlaceholder")}
        emptyText={t("common.commandEmpty")}
        title={t("common.commandTitle")}
      />
    </div>
  );
}
