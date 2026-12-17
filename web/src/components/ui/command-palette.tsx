import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Search } from "lucide-react";
import { useEffect, useMemo, useState, type KeyboardEvent, type ReactNode } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";

export interface CommandPaletteItem {
  id: string;
  label: string;
  group?: string;
  keywords?: string[];
  hint?: string;
  icon?: ReactNode;
  onSelect: () => void;
}

export function CommandPalette({
  open,
  onOpenChange,
  items,
  placeholder,
  emptyText,
  title,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  items: CommandPaletteItem[];
  placeholder?: string;
  emptyText?: string;
  title?: string;
}) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const [activeIndex, setActiveIndex] = useState(0);
  const resolvedPlaceholder = placeholder ?? t("common.commandInputPlaceholder");
  const resolvedEmptyText = emptyText ?? t("common.commandEmpty");
  const resolvedTitle = title ?? t("common.commandTitle");

  useEffect(() => {
    if (open) {
      setQuery("");
      setActiveIndex(0);
    }
  }, [open]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return items;
    return items.filter((item) => {
      const haystack = [item.label, item.group ?? "", ...(item.keywords ?? [])]
        .join(" ")
        .toLowerCase();
      return haystack.includes(q);
    });
  }, [items, query]);

  const safeActive = filtered.length === 0 ? -1 : Math.min(Math.max(0, activeIndex), filtered.length - 1);

  function select(item: CommandPaletteItem | undefined) {
    if (!item) return;
    onOpenChange(false);
    item.onSelect();
  }

  function handleKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      if (filtered.length > 0) setActiveIndex((safeActive + 1) % filtered.length);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      if (filtered.length > 0) {
        setActiveIndex((safeActive - 1 + filtered.length) % filtered.length);
      }
    } else if (e.key === "Enter") {
      e.preventDefault();
      select(filtered[safeActive]);
    } else if (e.key === "Escape") {
      e.preventDefault();
      onOpenChange(false);
    }
  }

  let lastGroup: string | undefined;

  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="rm-overlay fixed inset-0 z-40 bg-canvas/80 backdrop-blur-[1px]" />
        <DialogPrimitive.Content
          data-testid="command-palette"
          className="rm-palette fixed top-[12vh] left-1/2 z-50 flex max-h-[70vh] w-[calc(100vw-2rem)] max-w-[560px] -translate-x-1/2 flex-col overflow-hidden rounded-panel border border-hairline bg-panel shadow-panel focus:outline-none"
        >
          <DialogPrimitive.Title className="sr-only">{resolvedTitle}</DialogPrimitive.Title>
          <DialogPrimitive.Description className="sr-only">{resolvedTitle}</DialogPrimitive.Description>
          <div className="flex items-center gap-2 border-b border-hairline px-3">
            <Search className="h-3.5 w-3.5 shrink-0 text-tertiary" />
            <input
              data-testid="command-palette-input"
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setActiveIndex(0);
              }}
              onKeyDown={handleKeyDown}
              placeholder={resolvedPlaceholder}
              aria-label={resolvedPlaceholder}
              autoFocus
              className="h-12 w-full min-w-0 bg-transparent text-[14px] text-primary placeholder:text-tertiary focus:outline-none"
            />
          </div>
          <div className="flex-1 overflow-y-auto p-1.5">
            {filtered.length === 0 ? (
              <div className="px-2.5 py-6 text-center text-[12px] text-tertiary">{resolvedEmptyText}</div>
            ) : (
              filtered.map((item, idx) => {
                const showGroup = Boolean(item.group) && item.group !== lastGroup;
                if (item.group) lastGroup = item.group;
                return (
                  <div key={item.id}>
                    {showGroup ? (
                      <div className="px-2.5 pt-2 pb-1 text-[12px] font-medium uppercase tracking-[0.06em] text-tertiary">
                        {item.group}
                      </div>
                    ) : null}
                    <button
                      type="button"
                      data-testid={`command-palette-item-${item.id}`}
                      onMouseEnter={() => setActiveIndex(idx)}
                      onClick={() => select(item)}
                      className={cn(
                        "flex w-full items-center justify-between gap-2 rounded-control border px-2.5 py-2 text-left text-[14px] cursor-pointer",
                        idx === safeActive
                          ? "border-accent-border bg-elevated text-primary"
                          : "border-transparent text-secondary hover:bg-elevated hover:text-primary",
                      )}
                    >
                      <span className="flex min-w-0 items-center gap-2">
                        {item.icon ? <span className="shrink-0 text-tertiary">{item.icon}</span> : null}
                        <span className="truncate">{item.label}</span>
                      </span>
                      {item.hint ? (
                        <kbd className="shrink-0 rounded-control border border-hairline bg-canvas px-1.5 py-0.5 text-[12px] text-tertiary tabular-mono">
                          {item.hint}
                        </kbd>
                      ) : null}
                    </button>
                  </div>
                );
              })
            )}
          </div>
          <div className="border-t border-hairline px-4 py-2 text-[12px] text-tertiary tabular-mono">
            {t("common.commandFooter")}
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}
