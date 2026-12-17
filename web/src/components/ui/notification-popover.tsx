import { Popover } from "@arco-design/web-react";
import { useCallback, useEffect, useRef, type ReactNode } from "react";

/**
 * Shared customer-facing notification popover built on Arco Popover.
 *
 * The trigger is rendered inside a native ref-able <span> owned by this
 * wrapper so Arco Trigger always receives a single DOM element target,
 * regardless of whether the caller passes a Button, an icon, or a fragment.
 */
export function NotificationPopover({
  open,
  onOpenChange,
  trigger,
  panelId,
  panelLabel,
  panelTestId,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  trigger: ReactNode;
  panelId: string;
  panelLabel: string;
  panelTestId?: string;
  children: ReactNode;
}) {
  const triggerRef = useRef<HTMLSpanElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);

  const focusTrigger = useCallback(() => {
    triggerRef.current?.querySelector<HTMLElement>("button")?.focus();
  }, []);

  useEffect(() => {
    if (!open) return;
    let attempts = 0;
    let frame = 0;
    const focusPanel = () => {
      if (panelRef.current) {
        panelRef.current.focus();
        return;
      }
      if (attempts < 6) {
        attempts += 1;
        frame = window.requestAnimationFrame(focusPanel);
      }
    };
    frame = window.requestAnimationFrame(focusPanel);

    function handleKeyDown(event: KeyboardEvent) {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      onOpenChange(false);
      focusTrigger();
    }
    window.addEventListener("keydown", handleKeyDown);
    return () => {
      window.cancelAnimationFrame(frame);
      window.removeEventListener("keydown", handleKeyDown);
    };
  }, [focusTrigger, onOpenChange, open]);

  const handleVisibleChange = useCallback(
    (next: boolean) => {
      if (!next) {
        const active = typeof document !== "undefined" ? document.activeElement : null;
        if (panelRef.current && active instanceof Node && panelRef.current.contains(active)) {
          focusTrigger();
        }
      }
      onOpenChange(next);
    },
    [focusTrigger, onOpenChange],
  );

  return (
    <Popover
      trigger="click"
      position="br"
      popupVisible={open}
      onVisibleChange={handleVisibleChange}
      escToClose
      unmountOnExit
      content={
        <div
          ref={panelRef}
          id={panelId}
          role="dialog"
          aria-label={panelLabel}
          tabIndex={-1}
          data-testid={panelTestId}
          className="max-h-[min(70vh,460px)] overflow-y-auto outline-none"
          style={{ width: "min(300px, calc(100vw - 56px))" }}
        >
          {children}
        </div>
      }
      triggerProps={{
        clickOutsideToClose: true,
        escToClose: true,
        autoFitPosition: true,
        boundaryDistance: { left: 12, right: 12, top: 12, bottom: 12 },
        showArrow: false,
        popupStyle: { maxWidth: "none" },
      }}
    >
      <span ref={triggerRef} className="relative inline-flex">
        {trigger}
      </span>
    </Popover>
  );
}
