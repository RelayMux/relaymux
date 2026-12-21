import { ChevronRight, ChevronsLeft, ChevronsRight, Menu as MenuIcon, User } from "lucide-react";
import { useEffect, useId, useState, type KeyboardEvent, type ReactNode } from "react";
import { Button, CommandPalette, Drawer, NotificationPopover, StatusDot, type CommandPaletteItem, type SignalTone } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";
import { cn } from "@/lib/cn";
import { readSidebarCollapsed, writeSidebarCollapsed } from "./sidebar-state";
import { AppearanceControls, BrandMark, SearchTrigger, Topbar, TopbarIcon } from "./topbar";
import { useCommandPalette } from "./use-command-palette";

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
  announcementSlot,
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
  announcementSlot?: ReactNode;
  sidebarFooter?: ReactNode;
  sidebarVersionSlot?: ReactNode;
  onNavigateSurface?: (path: string) => void;
  commandItems?: CommandPaletteItem[];
  children: ReactNode;
}) {
  const { t } = useI18n();
  const isMobile = useMediaMatch("(max-width: 767px)", false);
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useCommandPalette();
  const [accountOpen, setAccountOpen] = useState(false);
  const [health, setHealth] = useState<HealthState | null>(null);
  const [sidebarCollapsed, setSidebarCollapsed] = useState<boolean>(() => readSidebarCollapsed());
  const accountPanelId = useId();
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

  function selectNav(id: string) {
    onSelectNav(id);
    setMobileMenuOpen(false);
    setAccountOpen(false);
  }

  function attribution() {
    return !brand.hideAttribution ? (
      <div data-testid="shell-attribution" className="flex min-w-0 flex-wrap items-center gap-1 text-xs text-fg-2">
        <span>{t("common.poweredBy")}</span>
        {onNavigateSurface ? <Button variant="ghost" size="sm" onClick={() => onNavigateSurface("/docs")}>{t("common.docs")}</Button> : null}
      </div>
    ) : null;
  }

  function healthStatus(compact: boolean) {
    return (
      <div data-testid="shell-health-status" title={healthTitle} className="flex min-w-0 items-center">
        <StatusDot tone={healthTone} label={compact ? undefined : healthLabel} />
        {compact ? <span className="sr-only">{healthLabel}</span> : null}
      </div>
    );
  }

  return (
    <div className="flex min-h-dvh min-w-0 flex-col bg-bg text-fg">
      <Topbar>
        <div className="flex h-[55px] min-w-0 items-center justify-between gap-2 px-3 sm:px-5">
          <div className="flex min-w-0 items-center gap-2 sm:gap-3">
            {isMobile ? <TopbarIcon label={t("common.menu")} data-testid="mobile-menu-trigger"
              onClick={() => setMobileMenuOpen(true)}><MenuIcon className="size-4" aria-hidden="true" /></TopbarIcon> : null}
            <div className="min-w-0" title={brand.brandName}><BrandMark name={brand.brandName} /></div>
            <SearchTrigger label={searchLabel} onOpen={() => setPaletteOpen(true)} />
          </div>
          <div className="flex shrink-0 items-center gap-1 sm:gap-2">
            {!isMobile ? topRightSlot : null}
            {notificationSlot}
            <AppearanceControls />
            {!isMobile && sidebarFooter ? (
              <NotificationPopover open={accountOpen} onOpenChange={setAccountOpen} panelId={accountPanelId}
                panelLabel={t("shell.accountMenu")} panelTestId="account-menu"
                trigger={<TopbarIcon label={t("shell.accountMenu")} data-testid="account-menu-toggle"
                  aria-haspopup="dialog" aria-expanded={accountOpen} aria-controls={accountOpen ? accountPanelId : undefined}>
                  <User className="size-4" aria-hidden="true" />
                </TopbarIcon>}>
                <div onClick={(event) => {
                  if ((event.target as HTMLElement).closest("button, a")) setAccountOpen(false);
                }}>{sidebarFooter}</div>
              </NotificationPopover>
            ) : null}
          </div>
        </div>
      </Topbar>
      {announcementSlot}

      <div className="flex min-w-0 flex-1">
        {!isMobile ? (
          <aside aria-label={consoleLabel} data-testid="desktop-sidebar" data-collapsed={sidebarCollapsed}
            className={cn("sticky top-14 flex h-[calc(100dvh-3.5rem)] shrink-0 flex-col border-r border-border bg-bg",
              sidebarCollapsed ? "w-14" : "w-[220px]")}>
            <div className="min-h-0 flex-1 overflow-y-auto p-2">
              <ShellNavigation items={navItems} current={activeNavId} label={consoleLabel}
                collapsed={sidebarCollapsed} onSelect={selectNav} />
            </div>
            <div className="grid shrink-0 gap-2 border-t border-border p-2.5">
              <div className={cn("flex gap-1", sidebarCollapsed ? "flex-col items-center" : "items-center justify-between")}>
                {healthStatus(sidebarCollapsed)}
                <TopbarIcon label={t(sidebarCollapsed ? "shell.expandSidebar" : "shell.collapseSidebar")}
                  data-testid="sidebar-collapse-toggle" aria-pressed={sidebarCollapsed}
                  onClick={() => setSidebarCollapsed((previous) => !previous)}>
                  {sidebarCollapsed ? <ChevronsRight className="size-4" /> : <ChevronsLeft className="size-4" />}
                </TopbarIcon>
              </div>
              {sidebarVersionSlot ? <div className="min-w-0">{sidebarVersionSlot}</div> : null}
              {!sidebarCollapsed ? attribution() : null}
            </div>
          </aside>
        ) : null}
        <main className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center justify-between gap-2 px-4 pt-4 sm:px-6">
            <div className="flex min-w-0 items-center gap-1.5 text-xs text-fg-2">
              <span className="truncate">{breadcrumbRoot}</span>
              {breadcrumbCurrent !== breadcrumbRoot ? <>
                <ChevronRight aria-hidden="true" className="size-3 shrink-0" />
                <span aria-current="page" className="truncate text-fg">{breadcrumbCurrent}</span>
              </> : null}
            </div>
            {!isMobile && sidebarCollapsed ? attribution() : null}
            {isMobile && topRightSlot ? <div className="flex flex-wrap items-center gap-2">{topRightSlot}</div> : null}
          </div>
          <div key={activeNavId} className="rm-view-enter min-w-0">{children}</div>
        </main>
      </div>

      {isMobile ? (
        <Drawer open={mobileMenuOpen} onOpenChange={setMobileMenuOpen}
          title={`${brand.brandName} · ${consoleLabel}`} placement="left" width={280}
          footer={<div className="grid w-full min-w-0 gap-3">
            {healthStatus(false)}
            {sidebarVersionSlot ? <div onClick={() => setMobileMenuOpen(false)}>{sidebarVersionSlot}</div> : null}
            {sidebarFooter}
            {attribution()}
          </div>}>
          <ShellNavigation items={navItems} current={activeNavId} label={consoleLabel} onSelect={selectNav} />
        </Drawer>
      ) : null}

      <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} items={commandItems} placeholder={searchLabel} />
    </div>
  );
}

function ShellNavigation({ items, current, label, collapsed, onSelect }: {
  items: NavItem[]; current: string; label: string; collapsed?: boolean; onSelect: (id: string) => void;
}) {
  function moveFocus(event: KeyboardEvent<HTMLDivElement>) {
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
    const options = Array.from(event.currentTarget.querySelectorAll<HTMLButtonElement>('button[role="menuitem"]'));
    if (!options.length) return;
    event.preventDefault();
    const index = options.indexOf(document.activeElement as HTMLButtonElement);
    const next = event.key === "Home" ? 0 : event.key === "End" ? options.length - 1
      : (index + (event.key === "ArrowDown" ? 1 : -1) + options.length) % options.length;
    options[next].focus();
  }
  const activeIndex = Math.max(0, items.findIndex((item) => item.id === current));
  return (
    <nav aria-label={label}>
      <div role="menu" aria-label={label} className="grid gap-1" onKeyDown={moveFocus}>
        {items.map(({ id, label: text, icon, group }, index) => (
          <div key={id} role="presentation">
            {!collapsed && group && group !== items[index - 1]?.group
              ? <div role="presentation" className="px-2 pt-3 pb-1 text-xs font-medium text-fg-2">{group}</div> : null}
            <Button variant="ghost" role="menuitem" title={collapsed ? text : undefined}
              aria-label={text} aria-current={current === id ? "page" : undefined} tabIndex={index === activeIndex ? 0 : -1}
              onClick={() => onSelect(id)} className={cn("w-full min-w-0 gap-2.5",
                collapsed ? "justify-center px-1" : "justify-start px-2",
                current === id && "bg-primary-soft text-primary hover:bg-primary-soft hover:text-primary")}>
              <span aria-hidden="true" className="shrink-0">{icon}</span>
              {!collapsed ? <span className="truncate">{text}</span> : null}
            </Button>
          </div>
        ))}
      </div>
    </nav>
  );
}
