import { Input as ArcoInput, List as ArcoList, Modal as ArcoModal } from "@arco-design/web-react";
import { Search } from "lucide-react";
import { useEffect, useMemo, useState, type KeyboardEvent, type ReactNode } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { useOverlayA11y } from "./overlay-a11y";
import "./overlays.css";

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
  useOverlayA11y(open, () => onOpenChange(false));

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

  return (
    <ArcoModal
      visible={open}
      onCancel={() => onOpenChange(false)}
      title={resolvedTitle}
      footer={null}
      closable={false}
      className="rm-arco-palette"
      wrapClassName="rm-arco-palette-wrap"
      style={{ top: "12vh", width: "min(560px, calc(100vw - 2rem))" }}
      alignCenter={false}
      mask
      maskClosable
      escToExit={false}
      focusLock
      autoFocus
      mountOnEnter
      unmountOnExit
    >
      <div data-testid="command-palette" className="flex min-h-0 flex-1 flex-col gap-3">
        <div className="flex shrink-0 items-center gap-2">
          <Search aria-hidden="true" className="h-4 w-4 shrink-0 text-arco-text-3" />
          <ArcoInput
            data-testid="command-palette-input"
            className="min-w-0 flex-1"
            value={query}
            onChange={(value) => {
              setQuery(value);
              setActiveIndex(0);
            }}
            onKeyDown={handleKeyDown}
            placeholder={resolvedPlaceholder}
            aria-label={resolvedPlaceholder}
            autoFocus
          />
        </div>
        <ArcoList
          className="min-h-0 flex-1 overflow-y-auto"
          size="small"
          bordered={false}
          split={false}
          dataSource={entries}
          noDataElement={
            <div className="px-2 py-6 text-center text-[12px] text-arco-text-3">
              {resolvedEmptyText}
            </div>
          }
          render={(entry, idx) => {
            const item = entry.item;
            return (
              <div key={item.id} role="listitem">
                {entry.showGroup ? (
                  <div className="px-2 pt-2 pb-1 text-[12px] font-medium uppercase tracking-[0.06em] text-arco-text-3">
                    {item.group}
                  </div>
                ) : null}
                <button
                  type="button"
                  data-testid={`command-palette-item-${item.id}`}
                  onMouseEnter={() => setActiveIndex(idx)}
                  onClick={() => select(item)}
                  className={cn(
                    "flex w-full items-center justify-between gap-2 rounded-arco-medium border px-2.5 py-2 text-left text-[14px] cursor-pointer",
                    idx === safeActive
                      ? "border-arco-primary-6 bg-arco-fill-2 text-arco-text-1"
                      : "border-transparent text-arco-text-2 hover:bg-arco-fill-2 hover:text-arco-text-1",
                  )}
                >
                  <span className="flex min-w-0 items-center gap-2">
                    {item.icon ? (
                      <span className="shrink-0 text-arco-text-3">{item.icon}</span>
                    ) : null}
                    <span className="truncate">{item.label}</span>
                  </span>
                  {item.hint ? (
                    <kbd className="shrink-0 rounded-arco-small border border-arco-border-2 bg-arco-fill-1 px-1.5 py-0.5 text-[12px] text-arco-text-3 tabular-mono">
                      {item.hint}
                    </kbd>
                  ) : null}
                </button>
              </div>
            );
          }}
        />
        <div className="shrink-0 border-t border-arco-border-2 pt-2 text-[12px] text-arco-text-3 tabular-mono">
          {t("common.commandFooter")}
        </div>
      </div>
    </ArcoModal>
  );
}
