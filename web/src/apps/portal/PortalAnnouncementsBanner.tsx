import { useEffect, useState } from "react";
import { Badge, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { apiRequest } from "@/lib/api";
import type { PublicAnnouncement } from "./types";

function levelTone(level: string): "accent" | "warning" | "danger" {
  if (level === "critical") return "danger";
  if (level === "warning") return "warning";
  return "accent";
}

export function PortalAnnouncementsBanner() {
  const { t } = useI18n();
  const [items, setItems] = useState<PublicAnnouncement[]>([]);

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

  if (items.length === 0) return null;

  function levelLabel(level: string): string {
    if (level === "critical") return t("portal.levelCritical");
    if (level === "warning") return t("portal.levelWarning");
    return t("portal.levelInfo");
  }

  return (
    <div data-testid="portal-announcements" className="space-y-3">
      {items.map((item) => (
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
            {item.created_at ? (
              <span className="shrink-0 text-[12px] text-arco-text-3">
                {new Date(item.created_at).toLocaleDateString()}
              </span>
            ) : null}
          </div>
        </Panel>
      ))}
    </div>
  );
}
