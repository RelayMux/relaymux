import { Activity } from "lucide-react";
import { Badge, Panel, StatusDot } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import { DocsLatencyTester } from "./DocsLatencyTester";
import { statusAppearance } from "./m6-data";
import type { DocsAnnouncement, DocsGatewayEndpoint, DocsPublicStatus } from "./m6-types";
import { StatusTimeline } from "./StatusTimeline";

const announcementLevels = {
  critical: { tone: "danger", label: "docs.levelCritical" },
  warning: { tone: "warning", label: "docs.levelWarning" },
  info: { tone: "neutral", label: "docs.levelInfo" },
} as const;

export function DocsStatusSection({ status, announcements, baseUrl, endpoints }: {
  status: DocsPublicStatus | null;
  announcements: DocsAnnouncement[];
  baseUrl: string;
  endpoints: DocsGatewayEndpoint[];
}) {
  const { t, locale } = useI18n();
  const ts = useStorefrontText();
  const state = statusAppearance(status);
  const models = status?.models ?? [];

  return (
    <div className="min-w-0 space-y-4 md:space-y-6">
      <Panel bodyPadding="default" data-testid="docs-public-status">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <Activity className="size-4 shrink-0 text-primary" aria-hidden="true" />
            <h2 className="text-base font-semibold text-fg">{t("docs.publicStatusTitle")}</h2>
            <StatusDot tone={state.tone} label={ts(state.label)} />
          </div>
          <div className="flex flex-wrap gap-3 text-xs text-fg-3">
            {status?.version ? <span>{t("docs.version")} <span className="tabular-mono">{status.version}</span></span> : null}
            {status?.checked_at ? (
              <span>{t("docs.checkedAt")} <time dateTime={status.checked_at}>{new Date(status.checked_at).toLocaleString(locale)}</time></span>
            ) : null}
          </div>
        </div>
        {models.length > 0 ? (
          <div className="mt-4">
            <h3 className="text-sm font-medium text-fg-2">{ts("sfStatusConfiguredRoutes")}</h3>
            <ul className="mt-2 flex flex-wrap gap-1.5">
              {models.map((model) => (
                <li key={model.id} className="max-w-full min-w-0">
                  <Badge tone={model.available ? "healthy" : "warning"} className="max-w-full gap-1.5 whitespace-normal">
                    <StatusDot tone={model.available ? "healthy" : "warning"} className="shrink-0" />
                    <span className="min-w-0 break-words">
                      {model.display_name || model.id} · {model.available ? t("docs.available") : t("docs.unavailable")}
                    </span>
                  </Badge>
                </li>
              ))}
            </ul>
          </div>
        ) : null}
      </Panel>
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
