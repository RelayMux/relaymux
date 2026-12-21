import { AppearanceControls, BrandMark } from "@/components/shell/topbar";
import { Badge, StatusDot } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import type { BrandConfig, ThemeMode } from "@/lib/brand";
import { statusAppearance } from "./m6-data";
import type { DocsFooterLinks, DocsPortalModules, DocsPublicStatus } from "./m6-types";
import { StorefrontLink } from "./NavDropdown";

const footerKeys = [
  ["terms_url", "sfTerms"], ["privacy_url", "sfPrivacy"],
  ["support_url", "sfSupport"], ["community_url", "sfCommunity"],
] as const;

type FooterEntry = { href: string; label: string; external?: boolean };

export function StorefrontFooter({ brand, status, portalModules, footerLinks, hasFaq, onNavigate, onThemeChange }: {
  brand: BrandConfig;
  status: DocsPublicStatus | null;
  portalModules: DocsPortalModules;
  footerLinks: DocsFooterLinks;
  hasFaq: boolean;
  onNavigate: (path: string) => void;
  onThemeChange: (theme: ThemeMode) => void;
}) {
  const { t } = useI18n();
  const ts = useStorefrontText();
  const state = statusAppearance(status);
  const product: FooterEntry[] = [
    { href: "/models", label: ts("sfModels") },
    { href: "/models?compare=1", label: ts("sfCompareModels") },
    ...(portalModules.playground ? [{ href: "/portal/playground", label: ts("sfPlayground") }] : []),
    { href: "/portal/keys", label: ts("sfApiKeys") },
    { href: "/portal/billing", label: ts("sfDashboardBilling") },
  ];
  const developers: FooterEntry[] = [
    { href: "/docs", label: t("docs.quickstart") },
    { href: "/docs#client-config", label: ts("sfClientSetup") },
    { href: "/openapi.json", label: t("docs.openApi"), external: true },
    { href: "/llms.txt", label: "llms.txt", external: true },
    { href: "/docs#mcp", label: ts("sfMcpServer") },
    { href: "/status", label: ts("sfStatusLatency") },
  ];
  const resources: FooterEntry[] = [
    ...(hasFaq ? [{ href: "/#faq", label: "FAQ" }] : []),
    ...footerKeys.flatMap(([key, label]) => {
      const href = footerLinks[key];
      return href ? [{ href, label: ts(label), external: true }] : [];
    }),
  ];
  const groups = [
    { title: ts("sfProduct"), links: product, className: "md:col-span-3" },
    { title: ts("sfDevelopers"), links: developers, className: "md:col-span-3" },
    { title: ts("sfResources"), links: resources, className: "md:col-span-2" },
  ];

  return (
    <footer data-testid="storefront-footer" className="mt-8 border-t border-border">
      <div className="mx-auto grid max-w-[1280px] grid-cols-2 gap-6 px-4 py-8 md:grid-cols-12 md:px-6 md:py-12">
        <div className="flex min-w-0 flex-col items-start gap-3 md:col-span-4">
          <StorefrontLink href="/" onNavigate={onNavigate} className="min-w-0 rounded-md">
            <BrandMark name={brand.brandName} />
          </StorefrontLink>
          {brand.subtitle ? <p className="break-words text-sm text-fg-2">{brand.subtitle}</p> : null}
          <StorefrontLink href="/status" onNavigate={onNavigate} className="max-w-full rounded-md">
            <Badge tone={state.tone} className="max-w-full whitespace-normal">
              <StatusDot tone={state.tone} label={ts(state.label)} />
            </Badge>
          </StorefrontLink>
          <div className="flex items-center gap-1"><AppearanceControls testIds={false} onThemeChange={onThemeChange} /></div>
        </div>
        {groups.map((group) => group.links.length > 0 && (
          <div key={group.title} className={group.className}>
            <h2 className="text-sm font-semibold text-fg">{group.title}</h2>
            <ul className="mt-3 space-y-2.5">
              {group.links.map((entry) => (
                <li key={entry.label}>
                  <StorefrontLink href={entry.href} onNavigate={onNavigate} target={entry.external ? "_blank" : undefined}
                    className="inline-block rounded-sm text-sm text-fg-2 hover:text-primary hover:underline">
                    {entry.label}
                  </StorefrontLink>
                </li>
              ))}
            </ul>
          </div>
        ))}
      </div>
      <div className="border-t border-border">
        <div className="mx-auto flex max-w-[1280px] flex-wrap items-center justify-between gap-2 px-4 py-4 text-xs text-fg-3 md:px-6">
          <span className="break-words">© {new Date().getFullYear()} {brand.brandName}</span>
          {!brand.hideAttribution ? <span data-testid="agpl-attribution">{t("common.poweredBy")}</span> : null}
        </div>
      </div>
    </footer>
  );
}
