import { useI18n } from "@/i18n";
import { Button, CommandPalette, type CommandPaletteItem } from "@/components/ui";
import { AppearanceControls, BrandMark, SearchTrigger, Topbar } from "@/components/shell/topbar";
import { useCommandPalette } from "@/components/shell/use-command-palette";
import type { BrandConfig } from "@/lib/brand";
import { cn } from "@/lib/cn";

export type DocsSectionId = "catalog" | "quickstart" | "plans";

export function DocsHeader({ brand, section, models, onNavigate, onOpenModel }: {
  brand: BrandConfig;
  section: DocsSectionId;
  models: Array<{ id: string; displayName: string }>;
  onNavigate: (path: string) => void;
  onOpenModel: (id: string) => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useCommandPalette();
  const pages = [
    { id: "catalog", label: t("docs.modelsNav"), href: "/docs" },
    { id: "quickstart", label: t("docs.quickstart"), href: "/docs/quickstart" },
    { id: "plans", label: t("docs.plansTitle"), href: "/docs/plans" },
  ];
  const searchLabel = t("catalog.search");
  const items: CommandPaletteItem[] = [
    ...pages.map(({ id, label, href }) => ({
      id, label, group: t("common.navigateGroup"), keywords: [href], onSelect: () => onNavigate(href),
    })),
    { id: "key", label: t("catalog.getKey"), group: t("catalog.actionsGroup"), keywords: ["API key"], onSelect: () => onNavigate("/portal/keys") },
    { id: "console", label: t("common.openConsole"), group: t("catalog.actionsGroup"), onSelect: () => onNavigate("/portal") },
    ...models.map((model) => ({
      id: `model-${model.id}`, label: model.displayName, hint: model.id === model.displayName ? undefined : model.id,
      group: t("catalog.modelsGroup"), keywords: [model.id], onSelect: () => onOpenModel(model.id),
    })),
  ];
  return (
    <>
      <Topbar className="max-sm:static">
        <div className="mx-auto flex h-[55px] max-w-[1280px] items-center justify-between gap-2 px-4 md:px-6">
          <div className="flex min-w-0 items-center gap-2 sm:gap-3">
            <a href="/docs" className="min-w-0 rounded-md" title={brand.brandName} onClick={(event) => {
              if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
              event.preventDefault();
              onNavigate("/docs");
            }}><BrandMark name={brand.brandName} /></a>
            <SearchTrigger label={searchLabel} onOpen={() => setOpen(true)} />
          </div>
          <nav aria-label={t("docs.sectionsAria")} className="hidden min-w-0 items-center gap-0.5 sm:flex">
            {pages.map(({ id, label, href }) => (
              <DocsNavLink key={id} href={href} active={id === section} onNavigate={onNavigate}>{label}</DocsNavLink>
            ))}
          </nav>
          <div className="flex shrink-0 items-center gap-0.5 sm:gap-1.5">
            <AppearanceControls />
            <Button variant="primary" className="hidden lg:inline-flex" onClick={() => onNavigate("/portal")}>{t("common.openConsole")}</Button>
          </div>
        </div>
        <nav aria-label={t("docs.sectionsAria")} className="flex gap-1 overflow-x-auto border-t border-border px-3 py-1 sm:hidden">
          {pages.map(({ id, label, href }) => (
            <DocsNavLink key={id} href={href} active={id === section} onNavigate={onNavigate}>{label}</DocsNavLink>
          ))}
        </nav>
      </Topbar>
      <CommandPalette open={open} onOpenChange={setOpen} items={items} placeholder={searchLabel} />
    </>
  );
}

function DocsNavLink({ href, active, onNavigate, children }: {
  href: string; active: boolean; onNavigate: (path: string) => void; children: string;
}) {
  return (
    <a href={href} aria-current={active ? "page" : undefined}
      className={cn("shrink-0 rounded-md px-2.5 py-1.5 text-sm whitespace-nowrap text-fg-2 hover:bg-hover hover:text-fg",
        active && "bg-primary-soft text-primary hover:bg-primary-soft hover:text-primary")}
      onClick={(event) => {
        if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        onNavigate(href);
      }}>{children}</a>
  );
}
