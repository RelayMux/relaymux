import { Popover } from "radix-ui";
import { useRef, type ReactNode } from "react";
import { cn } from "@/lib/cn";
import { popupClass } from "./control-styles";

export function NotificationPopover({ open, onOpenChange, trigger, panelId, panelLabel, panelTestId, children }: {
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
  const dismissedOutside = useRef(false);

  return (
    <Popover.Root open={open} onOpenChange={onOpenChange}>
      <Popover.Trigger asChild aria-controls={open ? panelId : undefined}>
        <span ref={triggerRef} className="relative inline-flex">{trigger}</span>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content id={panelId} ref={panelRef} aria-label={panelLabel} data-testid={panelTestId}
          tabIndex={-1} align="end" sideOffset={6} collisionPadding={12}
          className={cn(popupClass, "w-[min(300px,calc(100vw-32px))] max-h-[min(70dvh,460px,var(--radix-popover-content-available-height))] overflow-y-auto p-3 outline-none")}
          onOpenAutoFocus={(event) => {
            event.preventDefault();
            dismissedOutside.current = false;
            panelRef.current?.focus();
          }}
          onInteractOutside={() => { dismissedOutside.current = true; }}
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            if (!dismissedOutside.current) triggerRef.current?.querySelector("button")?.focus();
          }}>
          {children}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
