import { Drawer as ArcoDrawer } from "@arco-design/web-react";
import { X } from "lucide-react";
import { useEffect, useId, useState, type ReactNode } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { parseMaxWidthPx, useOverlayA11y } from "./overlay-a11y";
import "./overlays.css";

type DrawerPlacement = "left" | "right";
type DrawerEffectivePlacement = "left" | "right" | "bottom";

const OVERLAY_CLOSE_CLASS =
  "inline-flex h-7 w-7 items-center justify-center rounded-arco-medium text-arco-text-2 transition-colors hover:bg-arco-fill-2 hover:text-arco-text-1 focus-visible:outline-2 focus-visible:outline-arco-primary-6 cursor-pointer";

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
  const titleId = useId();
  const isMobile = useMobileViewport();
  useOverlayA11y(open, () => onOpenChange(false));

  const effectivePlacement: DrawerEffectivePlacement = isMobile
    ? (mobilePlacement ?? (placement === "left" ? "left" : "bottom"))
    : placement;
  const customMaxWidth = parseMaxWidthPx(className, 0);
  const resolvedWidth =
    width ??
    (effectivePlacement === "bottom"
      ? "100%"
      : effectivePlacement === "left"
        ? customMaxWidth > 0
          ? `min(${customMaxWidth}px, 100vw)`
          : "min(260px, 85vw)"
        : `min(${customMaxWidth > 0 ? customMaxWidth : 520}px, 100vw)`);
  const resolvedHeight =
    effectivePlacement === "bottom" ? (height ?? "min(85vh, 640px)") : height;
  const resolvedCloseLabel =
    closeLabel ?? t(placement === "left" ? "common.closeMenu" : "common.closeDrawer");
  const dialogProps = {
    role: "dialog",
    "aria-modal": true,
    "aria-labelledby": titleId,
  };

  return (
    <ArcoDrawer
      {...dialogProps}
      visible={open}
      onCancel={() => onOpenChange(false)}
      title={
        <div className="min-w-0 pr-10 text-left">
          <div id={titleId} className="truncate">
            {title}
          </div>
          {subtitle ? (
            <p className="mt-0.5 truncate text-[14px] leading-5 font-normal text-arco-text-2">
              {subtitle}
            </p>
          ) : null}
        </div>
      }
      footer={footer ? <div className="flex items-center justify-end gap-2">{footer}</div> : null}
      closable
      closeIcon={
        <button
          type="button"
          aria-label={resolvedCloseLabel}
          className={OVERLAY_CLOSE_CLASS}
        >
          <X aria-hidden="true" className="h-3.5 w-3.5" />
        </button>
      }
      placement={effectivePlacement}
      width={resolvedWidth}
      height={resolvedHeight}
      className={cn("rm-arco-drawer", className)}
      wrapClassName="rm-arco-drawer-wrap"
      mask
      maskClosable
      escToExit={false}
      focusLock
      autoFocus
      mountOnEnter
      unmountOnExit
    >
      {children}
    </ArcoDrawer>
  );
}
