import { Bell } from "lucide-react";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Badge, Button } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useOnboardingText } from "@/i18n/onboarding";
import { apiRequest } from "@/lib/api";
import type { PublicAnnouncement } from "./types";

const PANEL_MAX_WIDTH = 336;

function levelTone(level: string): "accent" | "warning" | "danger" {
  if (level === "critical") return "danger";
  if (level === "warning") return "warning";
  return "accent";
}

export function PortalTopbarBell() {
  const { t } = useI18n();
  const tx = useOnboardingText();
  const [items, setItems] = useState<PublicAnnouncement[]>([]);
  const [open, setOpen] = useState(false);
  const [position, setPosition] = useState<{
    left: number;
    top: number;
    width: number;
    maxHeight: number;
  } | null>(null);
  const triggerRef = useRef<HTMLSpanElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const panelId = `portal-bell-panel-${useId().replace(/[^a-zA-Z0-9_-]/g, "")}`;

  useEffect(() => {
    let active = true;
    apiRequest<{ data?: PublicAnnouncement[] }>("/api/v1/public/announcements")
      .then((res) => {
        if (active) setItems(Array.isArray(res?.data) ? res.data : []);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, []);

  const computePosition = useCallback(() => {
    const rect = triggerRef.current?.getBoundingClientRect();
    if (!rect) return null;
    const width = Math.min(PANEL_MAX_WIDTH, Math.max(240, window.innerWidth - 16));
    const left = Math.min(
      Math.max(8, rect.right - width),
      Math.max(8, window.innerWidth - width - 8),
    );
    const top = rect.bottom + 6;
    return {
      left,
      top,
      width,
      maxHeight: Math.max(160, window.innerHeight - top - 10),
    };
  }, []);

  const closePanel = useCallback((returnFocus: boolean) => {
    setOpen(false);
    if (returnFocus) {
      triggerRef.current?.querySelector<HTMLButtonElement>("button")?.focus();
    }
  }, []);

  useEffect(() => {
    if (!open) return;
    const frame = window.requestAnimationFrame(() => panelRef.current?.focus());
    function handlePointerDown(event: MouseEvent) {
      if (
        event.target instanceof Node &&
        !panelRef.current?.contains(event.target) &&
        !triggerRef.current?.contains(event.target)
      ) {
        setOpen(false);
      }
    }
    function handleKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") {
        event.preventDefault();
        closePanel(true);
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
  }, [closePanel, computePosition, open]);

  function togglePanel() {
    if (open) {
      setOpen(false);
      return;
    }
    const next = computePosition();
    if (!next) return;
    setPosition(next);
    setOpen(true);
  }

  function levelLabel(level: string): string {
    if (level === "critical") return t("portal.levelCritical");
    if (level === "warning") return t("portal.levelWarning");
    return t("portal.levelInfo");
  }

  return (
    <>
      <span ref={triggerRef} className="relative inline-flex">
        <Button
          variant="secondary"
          size="icon"
          onClick={togglePanel}
          aria-label={t("portal.announcementsTitle")}
          title={t("portal.announcementsTitle")}
          aria-haspopup="dialog"
          aria-expanded={open}
          aria-controls={open ? panelId : undefined}
          data-testid="portal-notification-bell"
        >
          <Bell className="h-4 w-4" />
        </Button>
        <span
          data-testid="portal-notification-count"
          aria-live="polite"
          className={
            items.length > 0
              ? "pointer-events-none absolute -top-1 -right-1 inline-flex h-4 min-w-4 items-center justify-center rounded-full border border-panel bg-accent px-1 text-[12px] font-medium leading-none text-on-accent tabular-mono"
              : "pointer-events-none absolute -top-1 -right-1 inline-flex h-4 min-w-4 items-center justify-center rounded-full border border-hairline bg-elevated px-1 text-[12px] font-medium leading-none text-secondary tabular-mono"
          }
        >
          {items.length}
        </span>
      </span>
      {open && position && typeof document !== "undefined"
        ? createPortal(
            <div
              ref={panelRef}
              id={panelId}
              role="dialog"
              aria-label={t("portal.announcementsTitle")}
              tabIndex={-1}
              data-testid="portal-notification-popover"
              className="fixed z-[70] overflow-y-auto rounded-panel border border-hairline bg-panel p-4 shadow-panel outline-none"
              style={{
                left: position.left,
                top: position.top,
                width: position.width,
                maxHeight: position.maxHeight,
              }}
            >
              <div className="flex items-center justify-between gap-2">
                <h2 className="text-[16px] font-semibold text-primary">
                  {t("portal.announcementsTitle")}
                </h2>
                <Badge className="text-[12px]">{items.length}</Badge>
              </div>
              {items.length === 0 ? (
                <p className="mt-3 text-[14px] text-secondary">{tx("bellEmpty")}</p>
              ) : (
                <ul className="mt-3 space-y-2.5">
                  {items.map((item) => (
                    <li
                      key={item.id}
                      className="min-w-0 rounded-control border border-hairline bg-canvas p-3"
                    >
                      <div className="flex flex-wrap items-center gap-1.5">
                        {item.pinned ? (
                          <Badge tone="accent" className="text-[12px]">
                            {t("portal.pinned")}
                          </Badge>
                        ) : null}
                        <Badge tone={levelTone(item.level)} className="text-[12px]">
                          {levelLabel(item.level)}
                        </Badge>
                        {item.created_at ? (
                          <span className="ml-auto text-[12px] text-tertiary">
                            {new Date(item.created_at).toLocaleDateString()}
                          </span>
                        ) : null}
                      </div>
                      <div className="mt-1.5 break-words text-[14px] font-medium text-primary">
                        {item.title}
                      </div>
                      <p className="mt-1 whitespace-pre-wrap break-words text-[14px] text-secondary">
                        {item.body}
                      </p>
                    </li>
                  ))}
                </ul>
              )}
            </div>,
            document.body,
          )
        : null}
    </>
  );
}
