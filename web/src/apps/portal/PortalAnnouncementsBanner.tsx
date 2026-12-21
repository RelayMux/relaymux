import { X } from "lucide-react";
import { Badge, Button } from "@/components/ui";
import { useI18n } from "@/i18n";
import { dismissAnnouncement, isAnnouncementDismissed, useDismissedAnnouncements } from "@/lib/announcement-dismiss";
import { announcementTone } from "./use-portal-announcements";
import type { PublicAnnouncement } from "./types";

export function PortalAnnouncementsBanner({ items }: { items: PublicAnnouncement[] }) {
  const { t } = useI18n();
  const dismissed = useDismissedAnnouncements();
  const unread = items.filter((item) => !isAnnouncementDismissed(item, dismissed));
  if (!unread.length) return null;

  return (
    <section aria-label={t("portal.announcementsTitle")} data-testid="portal-announcements" className="bg-primary-soft">
      {unread.map((item) => (
        <div key={item.id} className="h-11 border-b border-border">
          <div className="mx-auto flex h-full min-w-0 max-w-[1280px] items-center justify-center gap-2 px-3 sm:px-5">
            <div className="flex min-w-0 items-center justify-center gap-2">
              {item.pinned ? <Badge tone="accent" className="hidden sm:inline-flex">{t("portal.pinned")}</Badge> : null}
              <Badge tone={announcementTone(item.level)} className="shrink-0">
                {t(item.level === "critical" ? "portal.levelCritical" : item.level === "warning" ? "portal.levelWarning" : "portal.levelInfo")}
              </Badge>
              <p className="min-w-0 truncate text-sm" title={`${item.title} — ${item.body}`}>
                <span className="font-semibold">{item.title}</span>
                {item.body ? <span className="text-fg-2"> · {item.body}</span> : null}
              </p>
            </div>
            <Button size="icon" variant="ghost" aria-label={t("portal.dismissAnnouncement")} data-testid="dismiss-announcement"
              onClick={() => dismissAnnouncement(item)}>
              <X className="size-4" aria-hidden="true" />
            </Button>
          </div>
        </div>
      ))}
    </section>
  );
}
