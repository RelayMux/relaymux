import { X } from "lucide-react";
import { useEffect, useState } from "react";
import { Badge, Button, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { apiRequest } from "@/lib/api";
import { dismissAnnouncement, isAnnouncementDismissed, useDismissedAnnouncements } from "./announcementDismiss";
import type { PublicAnnouncement } from "./types";

function levelTone(level: string): "accent" | "warning" | "danger" {
  if (level === "critical") return "danger";
  if (level === "warning") return "warning";
  return "accent";
}

export function PortalAnnouncementsBanner() {
  const { t } = useI18n();
  const [items, setItems] = useState<PublicAnnouncement[]>([]);
  const dismissed = useDismissedAnnouncements();

  useEffect(() => {
    let active = true;
    apiRequest<{ data: PublicAnnouncement[] }>("/api/v1/public/announcements")
      .then((res) => {
        if (active) setItems(res.data ?? []);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, []);

  const unread = items.filter((item) => !isAnnouncementDismissed(item, dismissed));
  if (unread.length === 0) return null;

  function levelLabel(level: string): string {
    if (level === "critical") return t("portal.levelCritical");
    if (level === "warning") return t("portal.levelWarning");
    return t("portal.levelInfo");
  }

  return (
    <div data-testid="portal-announcements" className="space-y-3">
      {unread.map((item) => (
        <Panel key={item.id} bodyPadding="default">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                {item.pinned ? (
                  <Badge tone="accent" className="text-[12px]">{t("portal.pinned")}</Badge>
                ) : null}
                <Badge tone={levelTone(item.level)} className="text-[12px]">
                  {levelLabel(item.level)}
                </Badge>
                <span className="text-[14px] font-medium text-arco-text-1">{item.title}</span>
              </div>
              <p className="mt-1.5 whitespace-pre-wrap text-[14px] text-arco-text-2">{item.body}</p>
            </div>
            <div className="flex shrink-0 items-center gap-1.5">
              {item.created_at ? (
                <span className="text-[12px] text-arco-text-3">
                  {new Date(item.created_at).toLocaleDateString()}
                </span>
              ) : null}
              <Button
                size="icon"
                variant="ghost"
                aria-label={t("portal.dismissAnnouncement")}
                data-testid="dismiss-announcement"
                onClick={() => dismissAnnouncement(item)}
              >
                <X className="h-4 w-4" aria-hidden="true" />
              </Button>
            </div>
          </div>
        </Panel>
      ))}
    </div>
  );
}
