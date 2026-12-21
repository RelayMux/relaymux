import { ChevronDown, SlidersHorizontal } from "lucide-react";
import { Popover } from "radix-ui";
import { useRef, useState, type KeyboardEvent } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { Button } from "./button";
import { popupClass } from "./control-styles";
import { Checkbox } from "./form-controls";

export interface TableColumnToggleOption {
  key: string;
  label: string;
  visible: boolean;
  hideable?: boolean;
}

export function TableColumnsMenu({ columns, onToggleColumn, label, lockedLabel, className }: {
  columns: TableColumnToggleOption[];
  onToggleColumn?: (key: string) => void;
  label: string;
  lockedLabel?: string;
  className?: string;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const body = useRef<HTMLDivElement>(null);
  const visibleCount = columns.filter((column) => column.visible).length;
  const toggleColumns = columns.filter((column) => column.hideable !== false);

  function handleNavigation(event: KeyboardEvent<HTMLDivElement>) {
    const options = Array.from(body.current?.querySelectorAll<HTMLButtonElement>('button[role="checkbox"]:not(:disabled)') ?? []);
    const index = options.indexOf(document.activeElement as HTMLButtonElement);
    let next: number;
    switch (event.key) {
      case "ArrowDown": next = (index + 1) % options.length; break;
      case "ArrowUp": next = index < 0 ? options.length - 1 : (index - 1 + options.length) % options.length; break;
      case "Home": next = 0; break;
      case "End": next = options.length - 1; break;
      case "Tab": setOpen(false); return;
      default: return;
    }
    event.preventDefault();
    options[next]?.focus();
  }

  if (!toggleColumns.length) return null;
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger asChild>
        <Button size="sm" variant="ghost" className={className} data-testid="table-columns-toggle"
          onKeyDown={(event) => {
            if (event.key === "ArrowDown" && !open) { event.preventDefault(); setOpen(true); }
          }}>
          <SlidersHorizontal aria-hidden="true" className="size-3.5" />
          {label}
          <ChevronDown aria-hidden="true" className={cn("size-3.5 transition-transform", open && "rotate-180")} />
        </Button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content aria-label={label} align="start" sideOffset={4} collisionPadding={12}
          className={cn(popupClass, "w-56 p-2")}>
          <div ref={body} data-testid="table-columns-menu" role="group" aria-label={label}
            onKeyDown={handleNavigation} className="grid max-h-72 gap-1 overflow-y-auto">
            {toggleColumns.map((column) => {
              const locked = column.visible && visibleCount <= 1;
              return (
                <Checkbox key={column.key} checked={column.visible} disabled={locked}
                  title={locked ? lockedLabel ?? t("table.keepOneColumn") : undefined}
                  className="min-w-0 rounded-sm px-1.5 py-1 hover:bg-hover"
                  onChange={() => onToggleColumn?.(column.key)}>
                  <span className="block truncate">{column.label}</span>
                </Checkbox>
              );
            })}
          </div>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
