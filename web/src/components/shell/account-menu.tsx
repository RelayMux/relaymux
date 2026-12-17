import { User } from "lucide-react";
import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { cn } from "@/lib/cn";

const MENU_WIDTH = 248;

export function CollapsedAccountMenu({
  label,
  children,
}: {
  label: string;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const [position, setPosition] = useState<{ left: number; bottom: number; width: number } | null>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const menuId = `shell-account-menu-${useId().replace(/[^a-zA-Z0-9_-]/g, "")}`;

  const computePosition = useCallback(() => {
    const rect = triggerRef.current?.getBoundingClientRect();
    if (!rect) return null;
    const width = Math.min(MENU_WIDTH, Math.max(200, window.innerWidth - 16));
    return {
      left: Math.min(Math.max(8, rect.right + 8), Math.max(8, window.innerWidth - width - 8)),
      bottom: Math.max(8, window.innerHeight - rect.bottom),
      width,
    };
  }, []);

  function openMenu() {
    const next = computePosition();
    if (!next) return;
    setPosition(next);
    setOpen(true);
  }

  const closeMenu = useCallback((returnFocus: boolean) => {
    setOpen(false);
    if (returnFocus) triggerRef.current?.focus();
  }, []);

  useEffect(() => {
    if (!open) return;
    const frame = window.requestAnimationFrame(() => {
      const first = menuRef.current?.querySelector<HTMLElement>(
        "button:not([disabled]), a[href], input, select, textarea, [tabindex]:not([tabindex='-1'])",
      );
      (first ?? menuRef.current)?.focus();
    });
    function handlePointerDown(event: MouseEvent) {
      if (
        event.target instanceof Node &&
        !menuRef.current?.contains(event.target) &&
        !triggerRef.current?.contains(event.target)
      ) {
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
      window.cancelAnimationFrame(frame);
      document.removeEventListener("mousedown", handlePointerDown);
      document.removeEventListener("keydown", handleKeyDown);
      window.removeEventListener("resize", handleReposition);
      window.removeEventListener("scroll", handleReposition, true);
    };
  }, [closeMenu, computePosition, open]);

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        onClick={() => (open ? closeMenu(false) : openMenu())}
        title={label}
        aria-label={label}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? menuId : undefined}
        data-testid="sidebar-account-menu-toggle"
        className={cn(
          "inline-flex h-9 w-9 items-center justify-center rounded-control border border-hairline bg-elevated text-secondary transition-colors hover:bg-hover hover:text-primary cursor-pointer",
          open ? "border-accent-border text-primary" : undefined,
        )}
      >
        <User className="h-4 w-4" />
      </button>
      {open && position && typeof document !== "undefined"
        ? createPortal(
            <div
              ref={menuRef}
              id={menuId}
              role="dialog"
              aria-label={label}
              tabIndex={-1}
              data-testid="sidebar-account-menu"
              className="fixed z-[70] max-h-[70vh] overflow-y-auto rounded-panel border border-hairline bg-panel p-5 shadow-panel outline-none"
              style={{ left: position.left, bottom: position.bottom, width: position.width }}
            >
              {children}
            </div>,
            document.body,
          )
        : null}
    </>
  );
}
