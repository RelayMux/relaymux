import {
  Activity, AudioLines, BookOpen, Box, Braces, ChevronDown, Code2, Columns3,
  FileJson, FileText, Gauge, Image, Layers, Link2, ListFilter, Menu, Play, Table2,
  Terminal, Video, Workflow,
} from "lucide-react";
import { useEffect, useState } from "react";
import { AppearanceControls, BrandMark, SearchTrigger, Topbar, TopbarIcon } from "@/components/shell/topbar";
import { useCommandPalette } from "@/components/shell/use-command-palette";
import { ClientProductIcon, CommandPalette, Drawer, ModelVendorIcon, StatusDot, type CommandPaletteItem } from "@/components/ui";
import { catalogModalities } from "@/components/ui/model-catalog-data";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import { fetchSession, type SessionState } from "@/lib/api";
import { useReferenceMoney } from "@/lib/display-currency-context";
import type { BrandConfig, ThemeMode } from "@/lib/brand";
import { cn } from "@/lib/cn";
import type { DocsRoute } from "@/lib/router";
import { useTheme } from "@/lib/theme";
import { MODALITY_LABELS, type CatalogRow, type Modality } from "./catalog";
import { CLIENT_TEMPLATE_LABELS, clientTemplateLabel } from "./m6-clients";
import { statusAppearance } from "./m6-data";
import type { DocsAnnouncement, DocsPortalModules, DocsPublicStatus } from "./m6-types";
import { NavDropdown, NavItemLabel, StorefrontLink, type NavEntry } from "./NavDropdown";
import { StorefrontNoticeBanner } from "./StorefrontNoticeBanner";

const modalityIcons = { LLM: Braces, Image, Video, Audio: AudioLines, Embedding: Box, Rerank: ListFilter };

export function DocsHeader({ brand, route, models, currency, status, announcements, registrationEnabled, portalModules, onNavigate, onOpenModel, onThemeChange }: {
  brand: BrandConfig;
  route: DocsRoute;
  models: CatalogRow[];
  currency: string;
  status: DocsPublicStatus | null;
  announcements: DocsAnnouncement[];
  registrationEnabled: boolean;
  portalModules: DocsPortalModules;
  onNavigate: (path: string) => void;
  onOpenModel: (id: string) => void;
  onThemeChange: (theme: ThemeMode) => void;
}) {
  const { t, locale, setLocale } = useI18n();
  const referenceMoney = useReferenceMoney();
  const ts = useStorefrontText();
  const { setTheme } = useTheme();
  const [paletteOpen, setPaletteOpen] = useCommandPalette();
  const [mobileOpen, setMobileOpen] = useState(false);
  const [openMenu, setOpenMenu] = useState("");
  const [scrolled, setScrolled] = useState(false);
  const [session, setSession] = useState<SessionState | null | undefined>();

  useEffect(() => {
    let active = true;
    void fetchSession()
      .then((value) => { if (active) setSession(value); })
      .catch(() => { if (active) setSession(null); });
    function onScroll() { setScrolled(window.scrollY > 24); }
    onScroll();
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      active = false;
      window.removeEventListener("scroll", onScroll);
    };
  }, []);

  const counts = new Map<Modality, number>();
  for (const model of models) counts.set(model.modality, (counts.get(model.modality) ?? 0) + 1);

  function modalityName(modality: Modality) {
    if (modality === "LLM") return ts("sfTextReasoning");
    if (modality === "Audio") return ts("sfAudioSpeech");
    return t(MODALITY_LABELS[modality]);
  }

  const modelGroups: NavEntry[][] = [
    [{ href: "/models", label: ts("sfAllModels"), icon: Layers, hint: models.length.toLocaleString(locale) }],
    catalogModalities.flatMap((modality) => {
      const count = counts.get(modality);
      return count ? [{
        href: `/models?modality=${modality.toLowerCase()}`,
        label: modalityName(modality),
        icon: modalityIcons[modality],
        hint: count.toLocaleString(locale),
      }] : [];
    }),
    [
      { href: "/models?compare=1", label: ts("sfCompareModels"), icon: Columns3 },
      { href: "/models?view=table", label: ts("sfPricingTable"), icon: Table2 },
    ],
  ];
  const developerGroups: NavEntry[][] = [
    [
      { href: "/docs", label: t("docs.quickstart"), icon: BookOpen },
      { href: "/docs#client-config", label: ts("sfClientSetup"), icon: Terminal, hint: "SDK / IDE" },
      { href: "/docs#api-examples", label: ts("sfOperations"), icon: Code2, hint: ts("sfOperationsHint") },
    ],
    [
      { href: "/llms.txt", label: "llms.txt", icon: FileText, hint: "Markdown", external: true },
      { href: "/openapi.json", label: t("docs.openApi"), icon: FileJson, hint: "JSON", external: true },
      { href: "/docs#mcp", label: ts("sfMcp"), icon: Workflow, iconNode: <ClientProductIcon clientId="mcp" size="sm" />, hint: "JSON-RPC" },
    ],
    [{ href: "/status#latency", label: ts("sfEndpointLatency"), icon: Gauge }],
  ];
  const groups = [
    { id: "models", label: ts("sfModels"), entries: modelGroups },
    { id: "docs", label: ts("sfDevelopers"), entries: developerGroups },
  ];

  const statusView = statusAppearance(status);
  const playground: NavEntry = { href: "/portal/playground", label: ts("sfPlayground"), icon: Play };
  const statusLink: NavEntry = { href: "/status", label: ts("sfStatus"), icon: Activity };
  const dashboard: NavEntry = { href: "/portal", label: ts("sfDashboard"), icon: Box };
  const account: NavEntry[] = session ? [
    ...(session.user.role === "admin" ? [{ href: "/admin", label: ts("sfAdmin"), icon: Gauge }] : []),
    dashboard,
  ] : [
    { href: "/portal", label: ts("sfSignIn"), icon: Link2 },
    registrationEnabled
      ? { href: "/portal/register", label: ts("sfSignUp"), icon: Link2 }
      : { href: "/portal/keys", label: ts("sfGetKey"), icon: Link2 },
  ];

  function asCommand(item: NavEntry, group: string): CommandPaletteItem {
    return {
      id: item.href, label: item.label, group, keywords: [item.href], hint: item.hint,
      icon: item.iconNode ?? <item.icon className="size-4" />,
      onSelect: item.external ? () => window.open(item.href, "_blank", "noopener,noreferrer") : () => onNavigate(item.href),
    };
  }

  const navGroup = t("common.navigateGroup");
  const items: CommandPaletteItem[] = [
    asCommand({ href: "/", label: ts("sfHome"), icon: Box }, navGroup),
    ...modelGroups.flatMap((group) => group.map((entry) => asCommand(entry, navGroup))),
    ...developerGroups[0].map((entry) => asCommand(entry, navGroup)),
    asCommand(statusLink, navGroup),
    ...(portalModules.playground ? [asCommand(playground, navGroup)] : []),
    ...account.map((entry) => asCommand(entry, navGroup)),
    ...Object.entries(CLIENT_TEMPLATE_LABELS).map(([id, label]) => asCommand(
      { href: `/docs?client=${id}#client-config`, label: clientTemplateLabel(label, t, ts), icon: Terminal, iconNode: <ClientProductIcon clientId={id} size="sm" /> },
      ts("sfClientSetup"),
    )),
    ...developerGroups[1].map((entry) => asCommand(entry, ts("sfDiscovery"))),
    asCommand(developerGroups[2][0], ts("sfDiscovery")),
    ...(["light", "dark"] as const).map((theme) => ({
      id: theme, label: ts(theme === "light" ? "sfLight" : "sfDark"),
      group: ts("sfAppearance"), onSelect: () => {
        setTheme(theme);
        onThemeChange(theme);
      },
    })),
    ...(["en", "zh-CN"] as const).map((language) => ({
      id: language, label: ts(language === "en" ? "sfEnglish" : "sfChinese"),
      group: ts("sfAppearance"), onSelect: () => setLocale(language),
    })),
    ...models.map((model) => {
      const modality = modalityName(model.modality);
      const rate = model.catalog.rate;
      const price = rate ? `${referenceMoney(rate.micro, currency)} / ${rate.basis === "tokens" ? "1M" : ts("sfPerCall")}` : ts("sfPerUnit");
      return {
        id: `model-${model.id}`, label: model.displayName, hint: `${modality} · ${price}`,
        icon: <ModelVendorIcon modelId={model.id} series={model.catalog.series} displayName={model.displayName} size="sm" />,
        group: ts("sfModels"), keywords: [model.id, modality, model.modality, price], onSelect: () => onOpenModel(model.id),
      };
    }),
  ];

  const linkClass = "inline-flex min-h-8 items-center justify-center gap-1.5 rounded-md px-2 text-sm font-medium text-fg-2 hover:bg-hover hover:text-fg";
  function renderAccount() {
    return account.map((entry, index) => (
      <StorefrontLink key={entry.href} href={entry.href} onNavigate={(href) => { setMobileOpen(false); onNavigate(href); }}
        className={index === account.length - 1
          ? "inline-flex min-h-8 items-center rounded-md bg-primary px-2.5 text-sm font-semibold text-primary-fg hover:brightness-95"
          : linkClass}>
        {entry.label}
      </StorefrontLink>
    ));
  }
  const mobileItems = [...(portalModules.playground ? [playground] : []), statusLink];
  const navigateMobile = (href: string) => { setMobileOpen(false); onNavigate(href); };

  return (
    <>
      <div className="sticky top-0 z-30">
        <StorefrontNoticeBanner items={announcements} onNavigate={onNavigate} />
        <Topbar data-testid="storefront-topbar" data-scrolled={scrolled}
          className="sf-topbar relative h-14 bg-transparent">
          <div className="mx-auto flex h-full max-w-[1280px] items-center justify-between gap-2 px-3 sm:px-4 lg:px-6">
            <div className="flex min-w-0 items-center gap-2 lg:gap-3">
              <StorefrontLink href="/" onNavigate={onNavigate} className="min-w-0 rounded" aria-label={brand.brandName}>
                <BrandMark name={brand.brandName} />
              </StorefrontLink>
              <SearchTrigger label={ts("sfSearch")} onOpen={() => setPaletteOpen(true)} className="shrink-0 rounded-md lg:w-[200px] xl:w-60" />
            </div>
            <nav className="hidden shrink-0 items-center gap-0.5 md:flex" aria-label={ts("sfNav")}>
              {groups.map(({ id, label, entries }) => (
                <NavDropdown key={id} label={label} groups={entries} active={route === id} open={openMenu === id}
                  onOpenChange={(value) => setOpenMenu((current) => value ? id : current === id ? "" : current)}
                  onNavigate={onNavigate} />
              ))}
              {portalModules.playground ? (
                <StorefrontLink href={playground.href} onNavigate={onNavigate} className={linkClass}>{playground.label}</StorefrontLink>
              ) : null}
              <StorefrontLink href="/status" onNavigate={onNavigate} title={ts(statusView.label)} aria-current={route === "status" ? "page" : undefined}
                className={cn(linkClass, route === "status" && "text-primary")}>
                <StatusDot tone={statusView.tone} />
                {statusLink.label}
              </StorefrontLink>
            </nav>
            <div className="flex shrink-0 items-center gap-0.5">
              <div className="flex md:hidden lg:flex"><AppearanceControls onThemeChange={onThemeChange} /></div>
              <div className="hidden items-center gap-1 md:flex">{session === undefined ? null : renderAccount()}</div>
              <TopbarIcon label={ts("sfOpenMenu")} className="md:hidden" onClick={() => setMobileOpen(true)} aria-haspopup="dialog">
                <Menu className="size-5" aria-hidden="true" />
              </TopbarIcon>
            </div>
          </div>
        </Topbar>
      </div>

      <Drawer title={ts("sfNav")} open={mobileOpen} onOpenChange={setMobileOpen}
        placement="right" mobilePlacement="right" width="min(360px, 100vw)" closeLabel={t("common.closeMenu")}>
        <nav className="space-y-2" aria-label={ts("sfNav")}>
          {groups.map(({ id, label, entries }) => (
            <details key={id} className="group rounded-lg border border-border p-1">
              <summary className="flex cursor-pointer list-none items-center justify-between rounded-md p-2 text-sm font-semibold">
                {label}<ChevronDown className="size-4 motion-safe:transition-transform group-open:rotate-180" aria-hidden="true" />
              </summary>
              {entries.flat().map((item) => (
                <StorefrontLink key={item.href} href={item.href} target={item.external ? "_blank" : undefined}
                  onNavigate={navigateMobile} className="flex min-h-10 items-center gap-2 rounded-md px-2 text-sm hover:bg-hover">
                  <NavItemLabel item={item} />
                </StorefrontLink>
              ))}
            </details>
          ))}
          {mobileItems.map((item) => (
            <StorefrontLink key={item.href} href={item.href} onNavigate={navigateMobile}
              className="flex min-h-10 items-center gap-2 rounded-md px-2 text-sm hover:bg-hover">
              <NavItemLabel item={item} />
              {item.href === "/status" ? <><StatusDot tone={statusView.tone} /><span className="sr-only">{ts(statusView.label)}</span></> : null}
            </StorefrontLink>
          ))}
          <div className="flex flex-wrap items-center gap-2 border-t border-border pt-3">{session === undefined ? null : renderAccount()}</div>
          <div className="flex items-center gap-2"><AppearanceControls testIds={false} onThemeChange={onThemeChange} /></div>
        </nav>
      </Drawer>
      <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} items={items} placeholder={ts("sfSearch")} />
    </>
  );
}
