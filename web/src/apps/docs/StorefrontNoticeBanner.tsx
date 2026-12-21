import { Megaphone, X } from "lucide-react";
import { TopbarIcon } from "@/components/shell/topbar";
import { useStorefrontText } from "@/i18n/storefront";
import { dismissAnnouncement, isAnnouncementDismissed, useDismissedAnnouncements } from "@/lib/announcement-dismiss";
import type { DocsAnnouncement } from "./m6-types";
import { StorefrontLink } from "./NavDropdown";

export function StorefrontNoticeBanner({ items, onNavigate }: {
  items: DocsAnnouncement[];
  onNavigate: (path: string) => void;
}) {
  const ts = useStorefrontText();
  const dismissed = useDismissedAnnouncements();
  const latest = items.reduce<DocsAnnouncement | undefined>((current, item) => {
    if (!item.pinned && item.level !== "critical" && item.level !== "warning") return current;
    return !current || Date.parse(item.created_at) > Date.parse(current.created_at) ? item : current;
  }, undefined);
  if (!latest || isAnnouncementDismissed(latest, dismissed)) return null;

  return (
    <div className="border-b border-border bg-primary-soft text-fg" data-testid="storefront-announcement">
      <div className="mx-auto flex h-[39px] max-w-[1280px] items-center justify-center gap-2 px-3 sm:px-6">
        <StorefrontLink href="/status#announcements" onNavigate={onNavigate}
          className="flex min-w-0 items-center gap-2 rounded px-1 text-sm hover:underline">
          <Megaphone className="size-4 shrink-0 text-primary" aria-hidden="true" />
          <span className="truncate font-medium">{latest.title}</span>
          <span className="hidden shrink truncate text-fg-2 sm:block">{latest.body}</span>
        </StorefrontLink>
        <TopbarIcon className="shrink-0" label={ts("sfDismissNotice")}
          data-testid="storefront-dismiss-announcement" onClick={() => dismissAnnouncement(latest)}>
          <X className="size-4" aria-hidden="true" />
        </TopbarIcon>
      </div>
    </div>
  );
}
