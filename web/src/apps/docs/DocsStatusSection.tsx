import { Badge, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { DocsLatencyTester } from "./DocsLatencyTester";
import type { DocsAnnouncement, DocsGatewayEndpoint } from "./m6-types";
import { StatusTimeline } from "./StatusTimeline";

const announcementLevels = {
  critical: { tone: "danger", label: "docs.levelCritical" },
  warning: { tone: "warning", label: "docs.levelWarning" },
  info: { tone: "neutral", label: "docs.levelInfo" },
} as const;

export function DocsStatusSection({ announcements, baseUrl, endpoints }: {
  announcements: DocsAnnouncement[];
  baseUrl: string;
  endpoints: DocsGatewayEndpoint[];
}) {
  const { t } = useI18n();

  return (
    <div className="min-w-0 space-y-4 md:space-y-6">
      <StatusTimeline />
      {announcements.length ? (
        <Panel id="announcements">
          <h2 className="border-b border-border px-4 py-4 text-base font-semibold md:px-5">{t("docs.announcementsTitle")}</h2>
          <div className="divide-y divide-border">
            {announcements.map((item) => {
              const level = announcementLevels[item.level] ?? announcementLevels.info;
              return (
                <article key={item.id} className="p-4 md:p-5">
                  <div className="flex flex-wrap items-center gap-2">
                    {item.pinned ? <Badge tone="accent">{t("docs.pinned")}</Badge> : null}
                    <Badge tone={level.tone}>
                      {t(level.label)}
                    </Badge>
                    <h3 className="min-w-0 break-words text-sm font-medium">{item.title}</h3>
                  </div>
                  <p className="mt-1.5 whitespace-pre-wrap break-words text-sm text-fg-2">{item.body}</p>
                </article>
              );
            })}
          </div>
        </Panel>
      ) : null}
      <DocsLatencyTester baseUrl={baseUrl} endpoints={endpoints} />
    </div>
  );
}
