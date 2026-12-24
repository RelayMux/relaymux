import { Languages, Moon, Search, Sun } from "lucide-react";
import type { ComponentProps, ReactNode } from "react";
import { Button } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { ThemeMode } from "@/lib/brand";
import { cn } from "@/lib/cn";
import { useDisplayCurrency } from "@/lib/display-currency-context";
import { useTheme } from "@/lib/theme";

export function Topbar({ className, ...props }: ComponentProps<"header">) {
  return <header {...props} className={cn("sticky top-0 z-30 border-b border-border bg-bg", className)} />;
}

export function BrandMark({ name }: { name: string }) {
  return (
    <span className="inline-flex min-w-0 items-center gap-2 font-semibold text-fg">
      <span aria-hidden="true" className="grid size-7 shrink-0 place-items-center rounded-md bg-primary text-xs font-bold text-primary-fg">
        {Array.from(name).slice(0, 2).join("").toUpperCase() || "RM"}
      </span>
      <span className="min-w-0 max-w-36 truncate">{name}</span>
    </span>
  );
}

export function TopbarIcon({ label, children, ...props }: ComponentProps<typeof Button> & { label: string; children: ReactNode }) {
  return <Button size="icon" variant="ghost" aria-label={label} title={label} {...props}>{children}</Button>;
}

export function AppearanceControls({ testIds = true, onThemeChange }: {
  testIds?: boolean;
  onThemeChange?: (theme: ThemeMode) => void;
} = {}) {
  const { locale, t, toggleLocale } = useI18n();
  const { theme, toggleTheme } = useTheme();
  const display = useDisplayCurrency();

  return (
    <>
      {display.selected ? <TopbarIcon label={t("common.toggleCurrency")}
        onClick={() => display.select(display.selected === "CNY" ? "USD" : "CNY")}
        title={display.fx ? `${display.selected} · ${display.fx.source} · ${display.fx.quoted_at}${display.fx.stale ? ` · ${t("common.staleCurrency")}` : ""}` : t("common.missingCurrency")}>
        <span aria-hidden className="font-mono text-sm">{display.selected === "CNY" ? "¥" : "$"}{display.fx?.stale ? "*" : ""}</span>
      </TopbarIcon> : null}
      <TopbarIcon label={t("common.toggleLanguage")} onClick={toggleLocale} data-testid={testIds ? "locale-toggle" : undefined}>
        <Languages className="size-4" aria-hidden="true" />
        <span className="sr-only">{locale === "en" ? "EN" : "ZH"}</span>
      </TopbarIcon>
      <TopbarIcon label={t("common.toggleTheme")} onClick={() => {
        toggleTheme();
        onThemeChange?.(theme === "dark" ? "light" : "dark");
      }} data-testid={testIds ? "theme-toggle" : undefined}>
        {theme === "dark" ? <Sun className="size-4" aria-hidden="true" /> : <Moon className="size-4" aria-hidden="true" />}
      </TopbarIcon>
    </>
  );
}

export function SearchTrigger({ label, onOpen, className }: { label: string; onOpen: () => void; className?: string }) {
  return (
    <Button variant="outline" aria-label={label} aria-haspopup="dialog" data-testid="command-palette-trigger"
      onClick={onOpen} className={cn("size-8 justify-center gap-2 rounded-full border-border bg-input-bg p-0 text-fg-2 lg:w-48 lg:justify-start lg:px-2.5 xl:w-60", className)}>
      <Search className="size-4 shrink-0" aria-hidden="true" />
      <span className="hidden min-w-0 flex-1 truncate text-left text-xs lg:block">{label}</span>
      <span aria-hidden="true" className="hidden shrink-0 gap-0.5 lg:flex">
        <kbd className="rounded-sm border border-border bg-hover px-1 text-xs">⌘</kbd>
        <kbd className="rounded-sm border border-border bg-hover px-1 text-xs">K</kbd>
      </span>
    </Button>
  );
}
