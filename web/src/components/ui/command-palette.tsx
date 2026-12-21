import { Dialog } from "radix-ui";
import { Search } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { DialogBackdrop } from "./dialog-parts";
import { Input } from "./input";
import { useDialogFocus } from "./overlay-a11y";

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
  const focus = useDialogFocus();
  const pendingAction = useRef<(() => void) | null>(null);
  const listId = useId();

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

  const entries = useMemo(() => {
    let lastGroup: string | undefined;
    return filtered.map((item) => {
      const showGroup = Boolean(item.group) && item.group !== lastGroup;
      if (item.group) lastGroup = item.group;
      return { item, showGroup };
    });
  }, [filtered]);

  const safeActive = filtered.length === 0 ? -1 : Math.min(Math.max(0, activeIndex), filtered.length - 1);

  useEffect(() => {
    if (open && safeActive >= 0) {
      document.getElementById(`${listId}-${safeActive}`)?.scrollIntoView?.({ block: "nearest" });
    }
  }, [open, listId, safeActive]);

  function select(item: CommandPaletteItem | undefined) {
    if (!item) return;
    pendingAction.current = item.onSelect;
    onOpenChange(false);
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
    }
  }

  const search = query.trim();
  const highlight = (text: string) => {
    const index = text.toLowerCase().indexOf(search.toLowerCase());
    if (!search || index < 0) return text;
    return <>{text.slice(0, index)}<mark className="rounded-sm bg-primary-soft text-primary">{text.slice(index, index + search.length)}</mark>{text.slice(index + search.length)}</>;
  };

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <DialogBackdrop />
        <Dialog.Content onOpenAutoFocus={focus.onOpenAutoFocus} aria-describedby={undefined}
          onCloseAutoFocus={(event) => {
            focus.onCloseAutoFocus(event);
            // Release the palette focus trap before an action can open another dialog.
            const action = pendingAction.current;
            pendingAction.current = null;
            action?.();
          }}
          className="rm-dialog fixed top-[12dvh] left-1/2 z-[1001] flex max-h-[76dvh] w-[min(560px,calc(100vw-2rem))] -translate-x-1/2 flex-col rounded-xl border border-border bg-card p-4 text-fg shadow-floating">
          <Dialog.Title className="sr-only">{resolvedTitle}</Dialog.Title>
          <div data-testid="command-palette" className="flex min-h-0 flex-1 flex-col gap-3">
            <Input data-testid="command-palette-input" value={query} role="combobox" aria-autocomplete="list"
              aria-expanded="true" aria-controls={listId} aria-activedescendant={safeActive >= 0 ? `${listId}-${safeActive}` : undefined}
              onChange={(event) => { setQuery(event.target.value); setActiveIndex(0); }}
              onKeyDown={handleKeyDown} placeholder={resolvedPlaceholder} aria-label={resolvedPlaceholder}
              leadingIcon={<Search className="size-4" />} />
            <div id={listId} role="listbox" aria-label={resolvedTitle} className="min-h-0 flex-1 overflow-y-auto">
              {entries.map(({ item, showGroup }, index) => (
                <div key={item.id} role="presentation">
                  {showGroup ? <div aria-hidden="true" className="px-2 pt-2 pb-1 text-xs font-medium text-fg-2">{item.group}</div> : null}
                  <div id={`${listId}-${index}`} role="option" aria-selected={index === safeActive}
                    data-testid={`command-palette-item-${item.id}`} onPointerMove={() => setActiveIndex(index)}
                    onMouseDown={(event) => event.preventDefault()} onClick={() => select(item)}
                    className={cn("flex cursor-pointer items-center justify-between gap-2 rounded-md border border-transparent px-2.5 py-2 text-sm",
                      index === safeActive ? "border-primary-border bg-primary-soft text-fg" : "text-fg-2 hover:bg-hover")}>
                    <span className="flex min-w-0 items-center gap-2">
                      {item.icon ? <span aria-hidden="true" className="shrink-0 text-fg-2">{item.icon}</span> : null}
                      <span className="truncate">{highlight(item.label)}</span>
                    </span>
                    {item.hint ? <kbd className="shrink-0 rounded-sm border border-border bg-hover px-1.5 text-xs text-fg-2">{item.hint}</kbd> : null}
                  </div>
                </div>
              ))}
            </div>
            {!entries.length ? <p role="status" className="px-2 py-4 text-center text-xs text-fg-2">{resolvedEmptyText}</p> : null}
            <div className="border-t border-border pt-2 text-xs text-fg-2 tabular-mono">{t("common.commandFooter")}</div>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
