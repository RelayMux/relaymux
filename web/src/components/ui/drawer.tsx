import { Dialog } from "radix-ui";
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { DialogBackdrop, DialogHeading } from "./dialog-parts";
import { parseMaxWidthPx, useDialogFocus } from "./overlay-a11y";

type DrawerPlacement = "left" | "right";
type DrawerEffectivePlacement = "left" | "right" | "bottom";

function readMobileViewport(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  return window.matchMedia("(max-width: 639px)").matches;
}

function useMobileViewport(): boolean {
  const [mobile, setMobile] = useState(readMobileViewport);

  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const query = window.matchMedia("(max-width: 639px)");
    const onChange = (event: MediaQueryListEvent) => setMobile(event.matches);
    setMobile(query.matches);
    query.addEventListener("change", onChange);
    return () => query.removeEventListener("change", onChange);
  }, []);

  return mobile;
}

export interface DrawerProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  subtitle?: string;
  children: ReactNode;
  footer?: ReactNode;
  className?: string;
  placement?: DrawerPlacement;
  mobilePlacement?: DrawerEffectivePlacement;
  width?: number | string;
  height?: number | string;
  closeLabel?: string;
}

export function Drawer({
  open,
  onOpenChange,
  title,
  subtitle,
  children,
  footer,
  className,
  placement = "right",
  mobilePlacement,
  width,
  height,
  closeLabel,
}: DrawerProps) {
  const { t } = useI18n();
  const isMobile = useMobileViewport();
  const focus = useDialogFocus();
  const openedAt = useRef(0);

  useLayoutEffect(() => {
    if (open) openedAt.current = performance.now();
  }, [open]);

  const effectivePlacement: DrawerEffectivePlacement = isMobile
    ? (mobilePlacement ?? (placement === "left" ? "left" : "bottom"))
    : placement;
  const customMaxWidth = parseMaxWidthPx(className, 0);
  const resolvedWidth = effectivePlacement === "bottom"
    ? "100%"
    : width ?? (effectivePlacement === "left" && !customMaxWidth ? "min(260px, 85vw)"
      : `min(${customMaxWidth || 520}px, 100vw)`);
  const resolvedHeight = effectivePlacement === "bottom" ? (height ?? "min(85dvh, 640px)") : height;
  const resolvedCloseLabel =
    closeLabel ?? t(placement === "left" ? "common.closeMenu" : "common.closeDrawer");
  const positions = {
    left: "inset-y-0 left-0 rounded-r-sheet",
    right: "inset-y-0 right-0 rounded-l-sheet",
    bottom: "inset-x-0 bottom-0 rounded-t-sheet",
  };
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <DialogBackdrop />
        <Dialog.Content
          {...focus}
          onPointerDownOutside={(event) => {
            // Radix can defer an outside press from the exit animation until the click reopens the drawer.
            if (event.detail.originalEvent.timeStamp < openedAt.current) event.preventDefault();
          }}
          {...(!subtitle ? { "aria-describedby": undefined } : {})}
          data-placement={effectivePlacement}
          style={{ width: resolvedWidth, height: resolvedHeight }}
          className={cn("rm-drawer fixed z-[1001] flex max-h-dvh max-w-full flex-col overflow-hidden border border-border bg-card text-fg shadow-floating",
            className, positions[effectivePlacement])}
        >
          <DialogHeading title={title} description={subtitle} closeLabel={resolvedCloseLabel} />
          <div className="min-h-0 flex-1 overflow-auto px-5 py-4">{children}</div>
          {footer ? <footer className="flex shrink-0 flex-wrap justify-end gap-2 border-t border-border px-5 py-3">{footer}</footer> : null}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
