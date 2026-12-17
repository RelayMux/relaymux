import { ChevronsLeft, ChevronsRight, Contrast, Menu, Search } from "lucide-react";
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
import { CollapsedAccountMenu } from "./account-menu";
import { readSidebarCollapsed, writeSidebarCollapsed } from "./sidebar-state";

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
  notificationSlot,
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
  notificationSlot?: ReactNode;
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
  const [sidebarCollapsed, setSidebarCollapsed] = useState<boolean>(() => readSidebarCollapsed());

  useEffect(() => {
    writeSidebarCollapsed(sidebarCollapsed);
  }, [sidebarCollapsed]);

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

  const renderNav = (collapsed: boolean) => (
    <nav
      className={cn("flex flex-col gap-0.5 py-3", collapsed ? "px-2" : "px-2.5")}
      aria-label={consoleLabel}
    >
      {navItems.map((item, idx) => {
        const active = item.id === activeNavId;
        const showGroup = Boolean(item.group) && item.group !== navItems[idx - 1]?.group;
        return (
          <Fragment key={item.id}>
            {showGroup && !collapsed ? (
              <div className="px-2.5 pt-3 pb-1 text-[12px] font-medium uppercase tracking-[0.08em] text-tertiary">
                {item.group}
              </div>
            ) : null}
            <button
              type="button"
              onClick={() => {
                onSelectNav(item.id);
                setMobileMenuOpen(false);
              }}
              title={collapsed ? item.label : undefined}
              aria-label={collapsed ? item.label : undefined}
              className={cn(
                "flex h-9 w-full items-center rounded-control border text-left text-[14px] font-medium transition-colors cursor-pointer",
                collapsed ? "justify-center px-0" : "gap-2.5 px-2.5",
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
              {!collapsed ? <span className="truncate">{item.label}</span> : null}
            </button>
          </Fragment>
        );
      })}
    </nav>
  );

  const renderFooter = (collapsed: boolean) => (
    <div
      className={cn(
        "max-h-[70vh] shrink-0 overflow-y-auto border-t border-hairline py-3",
        collapsed ? "px-2" : "px-3",
      )}
    >
      <div
        data-testid="shell-health-status"
        title={health?.database ? `database: ${health.database}` : healthLabel}
        className={cn(
          "flex items-center rounded-control border border-hairline bg-canvas",
          collapsed ? "justify-center px-0 py-2" : "justify-between px-2.5 py-1.5",
        )}
      >
        {collapsed ? (
          <>
            <StatusDot tone={healthTone} className="text-secondary" />
            <span className="sr-only">{healthLabel}</span>
          </>
        ) : (
          <StatusDot tone={healthTone} label={healthLabel} className="text-secondary" />
        )}
      </div>
      {collapsed && sidebarFooter ? (
        <div className="mt-2 flex justify-center">
          <CollapsedAccountMenu label={t("shell.accountMenu")}>{sidebarFooter}</CollapsedAccountMenu>
        </div>
      ) : null}
      {!collapsed && sidebarFooter ? <div className="mt-2">{sidebarFooter}</div> : null}
      {!collapsed && !brand.hideAttribution ? (
        <div
          data-testid="shell-attribution"
          className="mt-2.5 flex items-center justify-between px-1 text-[12px] text-tertiary"
        >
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
      {/* Desktop Collapsible Sidebar (220px expanded / 60px icon rail) */}
      <aside
        data-testid="desktop-sidebar"
        className={cn(
          "hidden shrink-0 flex-col overflow-hidden border-r border-hairline bg-panel transition-[width] duration-200 md:sticky md:top-0 md:flex md:h-screen md:self-start",
          sidebarCollapsed ? "w-[60px]" : "w-[220px]",
        )}
      >
        <div
          className={cn(
            "flex h-12 shrink-0 items-center gap-2.5 border-b border-hairline",
            sidebarCollapsed ? "justify-center px-2" : "px-3.5",
          )}
        >
          <div
            title={brand.brandName}
            className="flex h-7 w-7 shrink-0 items-center justify-center rounded-control border border-accent-border bg-accent-subtle text-[12px] font-semibold text-accent tabular-mono"
          >
            {brand.brandName.slice(0, 2).toUpperCase()}
          </div>
          {!sidebarCollapsed ? (
            <div className="min-w-0">
              <div className="truncate text-[13px] font-semibold tracking-[-0.01em] text-primary">
                {brand.brandName}
              </div>
              <div className="truncate text-[12px] text-tertiary">{consoleLabel}</div>
            </div>
          ) : null}
        </div>
        <div className="min-h-0 min-w-0 flex-1 overflow-x-hidden overflow-y-auto">
          {renderNav(sidebarCollapsed)}
        </div>
        {renderFooter(sidebarCollapsed)}
      </aside>

      {/* Mobile Navigation Drawer */}
      <Dialog open={mobileMenuOpen} onOpenChange={setMobileMenuOpen}>
        <DrawerContent title={`${brand.brandName} · ${consoleLabel}`}>
          <div className="flex h-full flex-col justify-between">
            {renderNav(false)}
            {renderFooter(false)}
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
            <Button
              variant="ghost"
              size="icon"
              className="hidden md:inline-flex"
              onClick={() => setSidebarCollapsed((prev) => !prev)}
              aria-label={sidebarCollapsed ? t("shell.expandSidebar") : t("shell.collapseSidebar")}
              aria-pressed={sidebarCollapsed}
              data-testid="sidebar-collapse-toggle"
            >
              {sidebarCollapsed ? (
                <ChevronsRight className="h-4 w-4" />
              ) : (
                <ChevronsLeft className="h-4 w-4" />
              )}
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
            {sidebarCollapsed && !brand.hideAttribution ? (
              <div
                data-testid="shell-attribution"
                className="hidden min-w-0 items-center gap-1.5 border-l border-hairline pl-2 text-[12px] text-tertiary md:flex"
              >
                <span className="truncate">{t("common.poweredBy")}</span>
                {onNavigateSurface ? (
                  <button
                    type="button"
                    onClick={() => onNavigateSurface("/docs")}
                    className="shrink-0 text-secondary hover:text-primary cursor-pointer"
                  >
                    {t("common.docs")}
                  </button>
                ) : null}
              </div>
            ) : null}
          </div>

          <button
            type="button"
            data-testid="command-palette-trigger"
            onClick={() => setPaletteOpen(true)}
            aria-label={searchPlaceholder ?? t("common.searchPlaceholder")}
            className="flex h-9 shrink-0 items-center justify-between gap-2 rounded-control border border-hairline bg-canvas px-2 text-[12px] text-tertiary transition-colors hover:border-strong hover:text-primary cursor-pointer lg:w-72 lg:px-2.5"
          >
            <span className="flex min-w-0 items-center gap-2">
              <Search className="h-3.5 w-3.5 shrink-0" />
              <span className="hidden truncate whitespace-nowrap lg:inline">
                {searchPlaceholder ?? t("common.searchPlaceholder")}
              </span>
            </span>
            <kbd className="hidden shrink-0 rounded-control border border-hairline bg-panel px-1.5 py-0.5 text-[12px] text-secondary tabular-mono sm:inline">
              Cmd+K
            </kbd>
          </button>

          <div className="flex shrink-0 items-center gap-1.5">
            <Button
              variant="ghost"
              size="sm"
              onClick={toggleLocale}
              aria-label={t("common.toggleLanguage")}
              data-testid="locale-toggle"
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
            {notificationSlot}
            {topRightSlot}
          </div>
        </header>

        <main className="min-w-0 flex-1">
          <div key={activeNavId} className="rm-view-enter">
            {children}
          </div>
        </main>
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
