import { Check, ChevronDown, SlidersHorizontal } from "lucide-react";
import { useCallback, useEffect, useId, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { cn } from "@/lib/cn";
import { Button } from "./button";

export interface TableColumnToggleOption {
  key: string;
  label: string;
  visible: boolean;
  hideable?: boolean;
}

type MenuPosition =
  | { left: number; top: number; width: number; maxHeight: number }
  | { left: number; bottom: number; width: number; maxHeight: number };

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
  const [open, setOpen] = useState(false);
  const [position, setPosition] = useState<MenuPosition | null>(null);
  const menuId = `table-columns-menu-${useId().replace(/[^a-zA-Z0-9_-]/g, "")}`;
  const triggerRef = useRef<HTMLSpanElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const toggleColumns = columns.filter((column) => column.hideable !== false);
  const visibleCount = toggleColumns.filter((column) => column.visible).length;

  const computePosition = useCallback((): MenuPosition | null => {
    const rect = triggerRef.current?.getBoundingClientRect();
    if (!rect) return null;
    const width = Math.min(224, Math.max(160, window.innerWidth - 16));
    const left = Math.min(Math.max(8, rect.left), Math.max(8, window.innerWidth - width - 8));
    const estimatedHeight = Math.min(320, toggleColumns.length * 34 + 16);
    const placeAbove =
      rect.bottom + estimatedHeight + 8 > window.innerHeight && rect.top > estimatedHeight + 8;
    if (placeAbove) {
      return {
        left,
        bottom: Math.max(8, window.innerHeight - rect.top + 4),
        width,
        maxHeight: Math.min(estimatedHeight, Math.max(120, rect.top - 16)),
      };
    }
    const top = rect.bottom + 4;
    return {
      left,
      top,
      width,
      maxHeight: Math.min(estimatedHeight, Math.max(120, window.innerHeight - top - 8)),
    };
  }, [toggleColumns.length]);

  const closeMenu = useCallback((returnFocus: boolean) => {
    setOpen(false);
    if (returnFocus) {
      triggerRef.current?.querySelector<HTMLButtonElement>("button")?.focus();
    }
  }, []);

  function openMenu() {
    const next = computePosition();
    if (!next) return;
    setPosition(next);
    setOpen(true);
  }

  useEffect(() => {
    if (!open) return;
    const focusFrame = window.requestAnimationFrame(() => {
      const firstEnabled = itemRefs.current.find((item) => item && !item.disabled);
      (firstEnabled ?? menuRef.current)?.focus();
    });
    function handlePointerDown(event: MouseEvent) {
      if (event.target instanceof Node && !menuRef.current?.contains(event.target) && !triggerRef.current?.contains(event.target)) {
        setOpen(false);
      }
    }
    function handleKeyDown(event: globalThis.KeyboardEvent) {
      if (event.key === "Escape") {
        event.preventDefault();
        closeMenu(true);
      }
    }
    function handleReposition() {
      const next = computePosition();
      if (next) setPosition(next);
    }
    document.addEventListener("mousedown", handlePointerDown);
    document.addEventListener("keydown", handleKeyDown);
    window.addEventListener("resize", handleReposition);
    window.addEventListener("scroll", handleReposition, true);
    return () => {
      window.cancelAnimationFrame(focusFrame);
      document.removeEventListener("mousedown", handlePointerDown);
      document.removeEventListener("keydown", handleKeyDown);
      window.removeEventListener("resize", handleReposition);
      window.removeEventListener("scroll", handleReposition, true);
    };
  }, [closeMenu, computePosition, open]);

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
    const enabled = itemRefs.current.filter(
      (item): item is HTMLButtonElement => Boolean(item && !item.disabled),
    );
    if (enabled.length === 0) return;
    const activeIndex = enabled.indexOf(document.activeElement as HTMLButtonElement);
    let nextIndex = -1;
    if (event.key === "ArrowDown") nextIndex = activeIndex < 0 ? 0 : (activeIndex + 1) % enabled.length;
    else if (event.key === "ArrowUp") nextIndex = activeIndex < 0 ? enabled.length - 1 : (activeIndex - 1 + enabled.length) % enabled.length;
    else if (event.key === "Home") nextIndex = 0;
    else if (event.key === "End") nextIndex = enabled.length - 1;
    if (nextIndex >= 0) {
      event.preventDefault();
      enabled[nextIndex]?.focus();
    }
  }

  if (toggleColumns.length === 0) return null;

  return (
    <>
      <span ref={triggerRef} className={cn("inline-flex", className)}>
        <Button
          size="sm"
          variant="secondary"
          onClick={() => (open ? closeMenu(false) : openMenu())}
          onKeyDown={(event) => {
            if (event.key === "ArrowDown" && !open) {
              event.preventDefault();
              openMenu();
            }
          }}
          aria-haspopup="menu"
          aria-expanded={open}
          aria-controls={open ? menuId : undefined}
          data-testid="table-columns-toggle"
        >
          <SlidersHorizontal className="h-3.5 w-3.5" />
          <span>{label}</span>
          <ChevronDown className={cn("h-3.5 w-3.5 transition-transform", open ? "rotate-180" : undefined)} />
        </Button>
      </span>
      {open && position && typeof document !== "undefined"
        ? createPortal(
            <div
              ref={menuRef}
              id={menuId}
              role="menu"
              aria-label={label}
              tabIndex={-1}
              onKeyDown={handleMenuKeyDown}
              className="fixed z-[70] overflow-y-auto rounded-panel border border-hairline bg-panel p-1.5 shadow-panel outline-none"
              style={{
                left: position.left,
                top: "top" in position ? position.top : undefined,
                bottom: "bottom" in position ? position.bottom : undefined,
                width: position.width,
                maxHeight: position.maxHeight,
              }}
            >
              {toggleColumns.map((column, idx) => {
                const isLastVisible = column.visible && visibleCount <= 1;
                return (
                  <button
                    key={column.key}
                    ref={(node) => {
                      itemRefs.current[idx] = node;
                    }}
                    type="button"
                    role="menuitemcheckbox"
                    aria-checked={column.visible}
                    disabled={isLastVisible}
                    title={isLastVisible ? lockedLabel : undefined}
                    onClick={() => onToggleColumn?.(column.key)}
                    className={cn(
                      "flex w-full items-center justify-between gap-2 rounded-control px-2 py-1.5 text-left text-[12px] transition-colors",
                      isLastVisible
                        ? "cursor-not-allowed text-tertiary opacity-60"
                        : "cursor-pointer text-secondary hover:bg-elevated hover:text-primary",
                    )}
                  >
                    <span className="truncate">{column.label}</span>
                    <Check
                      className={cn(
                        "h-3.5 w-3.5 shrink-0 text-accent",
                        column.visible ? "opacity-100" : "opacity-0",
                      )}
                    />
                  </button>
                );
              })}
            </div>,
            document.body,
          )
        : null}
    </>
  );
}
