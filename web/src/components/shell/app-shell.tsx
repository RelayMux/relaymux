import {
  ChevronsLeft,
  ChevronsRight,
  Languages,
  Menu as MenuIcon,
  Moon,
  Search,
  Sun,
  User,
} from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  CommandPalette,
  Drawer,
  StatusDot,
  type CommandPaletteItem,
  type SignalTone,
} from "@/components/ui";
import {
  ConsoleAvatar,
  ConsoleBreadcrumb,
  ConsoleButton,
  ConsoleCard,
  ConsoleContent,
  ConsoleDropdown,
  ConsoleHeader,
  ConsoleIconButton,
  ConsoleLayout,
  ConsoleNavMenu,
  ConsoleSearchInput,
  ConsoleSider,
  ConsoleText,
} from "@/components/ui/console-layout";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";
import { cn } from "@/lib/cn";
import { useTheme } from "@/lib/theme";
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

function useMediaMatch(query: string, serverDefault: boolean): boolean {
  const [matches, setMatches] = useState(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
      return serverDefault;
    }
    return window.matchMedia(query).matches;
  });

  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mql = window.matchMedia(query);
    const onChange = (event: MediaQueryListEvent) => setMatches(event.matches);
    setMatches(mql.matches);
    mql.addEventListener("change", onChange);
    return () => mql.removeEventListener("change", onChange);
  }, [query]);

  return matches;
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
  sidebarVersionSlot,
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
  sidebarVersionSlot?: ReactNode;
  onNavigateSurface?: (path: string) => void;
  commandItems?: CommandPaletteItem[];
  children: ReactNode;
}) {
  const { theme, toggleTheme } = useTheme();
  const { toggleLocale, t } = useI18n();
  const isMobile = useMediaMatch("(max-width: 767px)", false);
  const isWide = useMediaMatch("(min-width: 1024px)", false);
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [accountOpen, setAccountOpen] = useState(false);
  const [health, setHealth] = useState<HealthState | null>(null);
  const [sidebarCollapsed, setSidebarCollapsed] = useState<boolean>(() => readSidebarCollapsed());
  const accountTriggerRef = useRef<HTMLButtonElement>(null);
  const accountPanelRef = useRef<HTMLDivElement>(null);

  const brandInitials = brand.brandName.slice(0, 2).toUpperCase() || "RM";
  const searchLabel = searchPlaceholder ?? t("common.searchPlaceholder");

  useEffect(() => {
    writeSidebarCollapsed(sidebarCollapsed);
  }, [sidebarCollapsed]);

  useEffect(() => {
    if (!isMobile) setMobileMenuOpen(false);
    else setAccountOpen(false);
  }, [isMobile]);

  useEffect(() => {
    setAccountOpen(false);
  }, [activeNavId]);

  useEffect(() => {
    if (!accountOpen) return;
    const frame = window.requestAnimationFrame(() => {
      const first = accountPanelRef.current?.querySelector<HTMLElement>(
        "button:not([disabled]), a[href], [tabindex]:not([tabindex='-1'])",
      );
      first?.focus();
    });
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      event.preventDefault();
      setAccountOpen(false);
      accountTriggerRef.current?.focus();
    };
    document.addEventListener("keydown", onKeyDown);
    return () => {
      window.cancelAnimationFrame(frame);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [accountOpen]);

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
  const healthTitle = health?.database ? `database: ${health.database}` : healthLabel;

  const selectNav = (id: string) => {
    onSelectNav(id);
    setMobileMenuOpen(false);
    setAccountOpen(false);
  };

  const openPalette = () => setPaletteOpen(true);

  const renderAttribution = (spread: boolean) => (
    <div
      data-testid="shell-attribution"
      className={cn(
        "flex min-w-0 items-center gap-2 text-[12px] text-arco-text-3",
        spread && "justify-between",
      )}
    >
      <span className="min-w-0 truncate">{t("common.poweredBy")}</span>
      {onNavigateSurface ? (
        <ConsoleButton
          type="text"
          size="mini"
          onClick={() => onNavigateSurface("/docs")}
        >
          {t("common.docs")}
        </ConsoleButton>
      ) : null}
    </div>
  );

  const accountDropdown = sidebarFooter ? (
    <ConsoleDropdown
      open={accountOpen}
      onOpenChange={setAccountOpen}
      position="br"
      droplist={
        <div
          ref={accountPanelRef}
          id="shell-account-panel"
          className="w-[280px] max-w-[calc(100vw-24px)]"
          role="dialog"
          aria-label={t("shell.accountMenu")}
          data-testid="account-menu"
          onClick={(event) => {
            const target = event.target as HTMLElement | null;
            if (target?.closest("button, a")) setAccountOpen(false);
          }}
        >
          <ConsoleCard bordered className="w-full">
            <ConsoleText type="secondary" className="mb-3 block text-[12px] font-medium">
              {t("shell.accountMenu")}
            </ConsoleText>
            {sidebarFooter}
          </ConsoleCard>
        </div>
      }
    >
      <button
        ref={accountTriggerRef}
        type="button"
        data-testid="account-menu-toggle"
        aria-label={t("shell.accountMenu")}
        aria-haspopup="dialog"
        aria-expanded={accountOpen}
        aria-controls={accountOpen ? "shell-account-panel" : undefined}
        title={t("shell.accountMenu")}
        className="inline-flex cursor-pointer items-center rounded-full focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-arco-primary-6"
      >
        <ConsoleAvatar size={32}>
          <User className="h-4 w-4" aria-hidden="true" />
        </ConsoleAvatar>
      </button>
    </ConsoleDropdown>
  ) : null;

  return (
    <>
      <ConsoleLayout className="rm-shell min-h-screen w-full text-arco-text-1">
        <ConsoleHeader className="rm-shell-header sticky top-0 z-30 flex h-[60px] items-center justify-between gap-3 px-5 py-2.5">
          <div className="flex min-w-0 flex-1 items-center gap-3">
            {isMobile ? (
              <ConsoleIconButton
                label={t("common.menu")}
                icon={<MenuIcon className="h-4 w-4" aria-hidden="true" />}
                onClick={() => setMobileMenuOpen(true)}
                testId="mobile-menu-trigger"
              />
            ) : null}
            <div className="flex min-w-0 shrink-0 items-center gap-2.5" title={brand.brandName}>
              <span
                aria-hidden="true"
                className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-arco-medium bg-arco-primary-6 text-[12px] font-semibold text-arco-white"
              >
                {brandInitials}
              </span>
              <span className="hidden min-w-0 truncate text-[18px] font-semibold leading-none text-arco-text-1 min-[420px]:inline">
                {brand.brandName}
              </span>
            </div>
            <span
              className="hidden max-w-[160px] min-w-0 truncate border-l border-arco-border-2 pl-3 text-[12px] text-arco-text-2 sm:inline-block"
              title={consoleLabel}
            >
              {consoleLabel}
            </span>
            {!isMobile && sidebarCollapsed && !brand.hideAttribution ? (
              <div className="flex min-w-0 items-center border-l border-arco-border-2 pl-3">
                {renderAttribution(false)}
              </div>
            ) : null}
          </div>

          <div className="flex shrink-0 items-center gap-2">
            {isWide ? (
              <div className="rm-header-search w-[264px]">
                <ConsoleSearchInput
                  testId="command-palette-trigger"
                  aria-label={searchLabel}
                  placeholder={searchLabel}
                  value=""
                  readOnly
                  onClick={openPalette}
                  onKeyDown={(event) => {
                    if (event.key === "Enter") {
                      event.preventDefault();
                      openPalette();
                    }
                  }}
                  onSearch={openPalette}
                />
              </div>
            ) : (
              <ConsoleIconButton
                label={searchLabel}
                icon={<Search className="h-4 w-4" aria-hidden="true" />}
                onClick={openPalette}
                testId="command-palette-trigger"
              />
            )}
            {!isMobile && topRightSlot ? (
              <div className="flex items-center gap-2">{topRightSlot}</div>
            ) : null}
            {notificationSlot ? <div className="flex items-center">{notificationSlot}</div> : null}
            <ConsoleIconButton
              label={t("common.toggleLanguage")}
              icon={<Languages className="h-4 w-4" aria-hidden="true" />}
              onClick={toggleLocale}
              testId="locale-toggle"
            />
            <ConsoleIconButton
              label={t("common.toggleTheme")}
              icon={
                theme === "dark" ? (
                  <Sun className="h-4 w-4" aria-hidden="true" />
                ) : (
                  <Moon className="h-4 w-4" aria-hidden="true" />
                )
              }
              onClick={toggleTheme}
              testId="theme-toggle"
            />
            {accountDropdown}
          </div>
        </ConsoleHeader>

        <ConsoleLayout hasSider={!isMobile} className="min-h-0 min-w-0 flex-1">
          {!isMobile ? (
            <ConsoleSider
              collapsed={sidebarCollapsed}
              className="bg-transparent"
              style={{
                position: "sticky",
                top: 60,
                alignSelf: "flex-start",
                height: "calc(100vh - 60px)",
                backgroundColor: "transparent",
                boxShadow: "none",
              }}
              ariaLabel={consoleLabel}
              testId="desktop-sidebar"
            >
              <div className="flex h-full min-h-0 flex-col">
                <nav
                  className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto"
                  aria-label={consoleLabel}
                >
                  <ConsoleNavMenu
                    items={navItems}
                    activeId={activeNavId}
                    collapsed={sidebarCollapsed}
                    ariaLabel={consoleLabel}
                    onSelect={selectNav}
                  />
                </nav>
                <div
                  className={cn(
                    "flex shrink-0 flex-col gap-2 border-t border-arco-border-2",
                    sidebarCollapsed ? "items-center p-2" : "p-3",
                  )}
                >
                  <div
                    className={cn(
                      "flex w-full",
                      sidebarCollapsed
                        ? "flex-col items-center gap-2"
                        : "items-center justify-between gap-2",
                    )}
                  >
                    <div
                      data-testid="shell-health-status"
                      title={healthTitle}
                      className={cn(
                        "flex min-w-0 items-center",
                        sidebarCollapsed ? "justify-center text-arco-text-3" : "text-arco-text-2",
                      )}
                    >
                      <StatusDot tone={healthTone} label={sidebarCollapsed ? undefined : healthLabel} />
                      {sidebarCollapsed ? <span className="sr-only">{healthLabel}</span> : null}
                    </div>
                    <ConsoleIconButton
                      label={
                        sidebarCollapsed ? t("shell.expandSidebar") : t("shell.collapseSidebar")
                      }
                      icon={
                        sidebarCollapsed ? (
                          <ChevronsRight className="h-4 w-4" aria-hidden="true" />
                        ) : (
                          <ChevronsLeft className="h-4 w-4" aria-hidden="true" />
                        )
                      }
                      onClick={() => setSidebarCollapsed((prev) => !prev)}
                      testId="sidebar-collapse-toggle"
                      pressed={sidebarCollapsed}
                      size="small"
                    />
                  </div>
                  {sidebarVersionSlot ? <div className="w-full min-w-0">{sidebarVersionSlot}</div> : null}
                  {!sidebarCollapsed && !brand.hideAttribution ? renderAttribution(true) : null}
                </div>
              </div>
            </ConsoleSider>
          ) : null}

          <ConsoleContent className="flex min-w-0 flex-1 flex-col bg-arco-bg-2 md:rounded-tl-[12px] md:border-t md:border-l md:border-arco-border-2">
            <div className="flex w-full flex-wrap items-start justify-between gap-2 px-6 pt-4">
              <div className="flex h-6 min-w-0 items-center">
                <ConsoleBreadcrumb items={[breadcrumbRoot, breadcrumbCurrent]} className="h-6" />
              </div>
              {isMobile && topRightSlot ? (
                <div className="flex flex-wrap items-center gap-2">{topRightSlot}</div>
              ) : null}
            </div>
            <div key={activeNavId} className="rm-view-enter min-w-0 flex-1">
              {children}
            </div>
          </ConsoleContent>
        </ConsoleLayout>
      </ConsoleLayout>

      {isMobile ? (
        <Drawer
          open={mobileMenuOpen}
          onOpenChange={setMobileMenuOpen}
          title={`${brand.brandName} · ${consoleLabel}`}
          placement="left"
          mobilePlacement="left"
          width={280}
          footer={
            <div className="flex w-full min-w-0 flex-col gap-3">
              <div
                data-testid="shell-health-status"
                title={healthTitle}
                className="flex min-w-0 items-center text-arco-text-2"
              >
                <StatusDot tone={healthTone} label={healthLabel} />
              </div>
              {sidebarVersionSlot ? <div onClickCapture={() => setMobileMenuOpen(false)}>{sidebarVersionSlot}</div> : null}
              {sidebarFooter ? <div className="min-w-0">{sidebarFooter}</div> : null}
              {!brand.hideAttribution ? renderAttribution(true) : null}
            </div>
          }
        >
          <nav className="min-w-0" aria-label={consoleLabel}>
            <ConsoleNavMenu
              items={navItems}
              activeId={activeNavId}
              collapsed={false}
              ariaLabel={consoleLabel}
              onSelect={selectNav}
            />
          </nav>
        </Drawer>
      ) : null}

      <CommandPalette
        open={paletteOpen}
        onOpenChange={setPaletteOpen}
        items={commandItems}
        placeholder={searchLabel}
        emptyText={t("common.commandEmpty")}
        title={t("common.commandTitle")}
      />
    </>
  );
}
