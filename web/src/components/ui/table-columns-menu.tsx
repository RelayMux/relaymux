import { Checkbox, Popover } from "@arco-design/web-react";
import { ChevronDown, SlidersHorizontal } from "lucide-react";
import {
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { Button } from "./button";

export interface TableColumnToggleOption {
  key: string;
  label: string;
  visible: boolean;
  hideable?: boolean;
}

function enabledCheckboxes(container: HTMLElement | null): HTMLInputElement[] {
  if (!container) return [];
  return Array.from(
    container.querySelectorAll<HTMLInputElement>('input[type="checkbox"]:not(:disabled)'),
  );
}

export function TableColumnsMenu({
  columns,
  onToggleColumn,
  label,
  lockedLabel,
  className,
}: {
  columns: TableColumnToggleOption[];
  onToggleColumn?: (key: string) => void;
  label: string;
  lockedLabel?: string;
  className?: string;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const contentRef = useRef<HTMLDivElement>(null);
  const rawId = useId().replace(/[^a-zA-Z0-9_-]/g, "");
  const triggerId = `table-columns-trigger-${rawId}`;
  const menuId = `table-columns-menu-${rawId}`;
  const toggleColumns = columns.filter((column) => column.hideable !== false);
  const visibleCount = columns.filter((column) => column.visible).length;
  const lockedText = lockedLabel ?? t("table.keepOneColumn");

  function closeMenu(returnFocus: boolean) {
    setOpen(false);
    if (returnFocus) {
      window.requestAnimationFrame(() => {
        document.getElementById(triggerId)?.focus();
      });
    }
  }

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    let frame = 0;
    let attempts = 0;
    const tryFocus = () => {
      if (cancelled) return;
      const container = contentRef.current;
      if (!container) {
        if (attempts++ < 5) frame = window.requestAnimationFrame(tryFocus);
        return;
      }
      const first = enabledCheckboxes(container)[0];
      (first ?? container).focus();
    };
    frame = window.requestAnimationFrame(tryFocus);
    return () => {
      cancelled = true;
      window.cancelAnimationFrame(frame);
    };
  }, [open]);

  function handleMenuKeyDown(event: ReactKeyboardEvent<HTMLDivElement>) {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      closeMenu(true);
      return;
    }
    if (event.key === "Tab") {
      setOpen(false);
      return;
    }
    const inputs = enabledCheckboxes(contentRef.current);
    if (inputs.length === 0) return;
    const activeIndex = inputs.indexOf(document.activeElement as HTMLInputElement);
    if (event.key === "Enter" && activeIndex >= 0) {
      event.preventDefault();
      inputs[activeIndex]?.click();
      return;
    }
    let nextIndex = -1;
    if (event.key === "ArrowDown") nextIndex = activeIndex < 0 ? 0 : (activeIndex + 1) % inputs.length;
    else if (event.key === "ArrowUp") {
      nextIndex = activeIndex < 0 ? inputs.length - 1 : (activeIndex - 1 + inputs.length) % inputs.length;
    } else if (event.key === "Home") nextIndex = 0;
    else if (event.key === "End") nextIndex = inputs.length - 1;
    if (nextIndex >= 0) {
      event.preventDefault();
      inputs[nextIndex]?.focus();
    }
  }

  if (toggleColumns.length === 0) return null;

  return (
    <Popover
      trigger="click"
      position="bl"
      title={label}
      popupVisible={open}
      onVisibleChange={(visible) => setOpen(visible)}
      escToClose
      content={
        <div
          ref={contentRef}
          id={menuId}
          role="group"
          aria-label={label}
          tabIndex={-1}
          onKeyDown={handleMenuKeyDown}
          data-testid="table-columns-menu"
          className="flex max-h-72 w-56 max-w-[calc(100vw_-_32px)] flex-col gap-1 overflow-y-auto outline-none"
        >
          {toggleColumns.map((column) => {
            const isLastVisible = column.visible && visibleCount <= 1;
            return (
              <div
                key={column.key}
                title={isLastVisible ? lockedText : undefined}
                className="min-w-0"
              >
                <Checkbox
                  checked={column.visible}
                  disabled={isLastVisible}
                  onChange={() => onToggleColumn?.(column.key)}
                  className="w-full"
                >
                  <span className="block max-w-[12rem] truncate text-[13px]">{column.label}</span>
                </Checkbox>
              </div>
            );
          })}
        </div>
      }
    >
      <span
        className={cn("inline-flex", className)}
        onKeyDown={(event) => {
          if (event.key === "ArrowDown" && !open) {
            event.preventDefault();
            setOpen(true);
          }
        }}
      >
        <Button
          id={triggerId}
          size="sm"
          variant="ghost"
          className="h-7 px-2 text-[12px] text-arco-text-2"
          aria-haspopup="dialog"
          aria-expanded={open}
          aria-controls={open ? menuId : undefined}
          data-testid="table-columns-toggle"
        >
          <SlidersHorizontal className="h-3.5 w-3.5" />
          <span>{label}</span>
          <ChevronDown
            className={cn("h-3.5 w-3.5 transition-transform", open ? "rotate-180" : undefined)}
          />
        </Button>
      </span>
    </Popover>
  );
}
