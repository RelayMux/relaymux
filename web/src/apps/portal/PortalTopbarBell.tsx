import { Bell } from "lucide-react";
import { useId, useState } from "react";
import { Badge, Button } from "@/components/ui";
import { NotificationPopover } from "@/components/ui/notification-popover";
import { useI18n } from "@/i18n";
import { useOnboardingText } from "@/i18n/onboarding";
import {
  countUnreadAnnouncements,
  dismissAllAnnouncements,
  isAnnouncementDismissed,
  useDismissedAnnouncements,
} from "@/lib/announcement-dismiss";
import { announcementTone } from "./use-portal-announcements";
import type { PublicAnnouncement } from "./types";

export function PortalTopbarBell({ items }: { items: PublicAnnouncement[] }) {
  const { t } = useI18n();
  const tx = useOnboardingText();
  const dismissed = useDismissedAnnouncements();
  const unreadCount = countUnreadAnnouncements(items, dismissed);
  const [open, setOpen] = useState(false);
  const panelId = `portal-bell-panel-${useId().replace(/[^a-zA-Z0-9_-]/g, "")}`;

  function levelLabel(level: string): string {
    if (level === "critical") return t("portal.levelCritical");
    if (level === "warning") return t("portal.levelWarning");
    return t("portal.levelInfo");
  }

  return (
    <NotificationPopover
      open={open}
      onOpenChange={setOpen}
      panelId={panelId}
      panelLabel={t("portal.announcementsTitle")}
      panelTestId="portal-notification-popover"
      trigger={
        <>
          <Button
            variant="secondary"
            size="icon"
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
              unreadCount > 0
                ? "pointer-events-none absolute -top-1 -right-1 inline-flex h-4 min-w-4 items-center justify-center rounded-full border border-card bg-primary px-1 text-[12px] font-medium leading-none text-primary-fg tabular-mono"
                : "pointer-events-none absolute -top-1 -right-1 inline-flex h-4 min-w-4 items-center justify-center rounded-full border border-border bg-hover px-1 text-[12px] font-medium leading-none text-fg-2 tabular-mono"
            }
          >
            {unreadCount}
          </span>
        </>
      }
    >
      <div className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <h2 className="m-0 text-[16px] font-semibold text-fg">
              {t("portal.announcementsTitle")}
            </h2>
            <Badge className="text-[12px]">
              <span className="tabular-mono">{items.length}</span>
            </Badge>
          </div>
          {unreadCount > 0 ? (
            <Button
              size="sm"
              variant="ghost"
              data-testid="portal-announcements-mark-all-read"
              onClick={() => {
                document.getElementById(panelId)?.focus();
                dismissAllAnnouncements(items);
              }}
            >
              {t("portal.markAllRead")}
            </Button>
          ) : null}
        </div>
        {items.length === 0 ? (
          <p className="text-[14px] text-fg-2">{tx("bellEmpty")}</p>
        ) : (
          <ul className="space-y-2.5">
            {items.map((item) => {
              const read = isAnnouncementDismissed(item, dismissed);
              return (
                <li
                  key={item.id}
                  className={`min-w-0 rounded-md p-3 ${read ? "bg-surface" : "bg-hover"}`}
                >
                  <div className="flex flex-wrap items-center gap-1.5">
                    {item.pinned ? (
                      <Badge tone="accent" className="text-[12px]">
                        {t("portal.pinned")}
                      </Badge>
                    ) : null}
                    <Badge tone={announcementTone(item.level)} className="text-[12px]">
                      {levelLabel(item.level)}
                    </Badge>
                    {read ? <Badge className="text-[12px]">{t("portal.announcementRead")}</Badge> : null}
                    {item.created_at ? (
                      <span className="ml-auto text-[12px] text-fg-3">
                        {new Date(item.created_at).toLocaleDateString()}
                      </span>
                    ) : null}
                  </div>
                  <div className="mt-1.5 break-words text-[14px] font-medium text-fg">
                    {item.title}
                  </div>
                  <p className="mt-1 whitespace-pre-wrap break-words text-[14px] text-fg-2">
                    {item.body}
                  </p>
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </NotificationPopover>
  );
}
