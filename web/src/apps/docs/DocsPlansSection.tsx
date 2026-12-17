import { Activity } from "lucide-react";
import { useEffect, useState } from "react";
import { Badge, StatusDot } from "@/components/ui";
import {
  DocsCard,
  DocsCol,
  DocsEmpty,
  DocsRow,
  DocsText,
  DocsTitle,
} from "@/components/ui/docs-layout";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { apiRequest, formatMicroAmount } from "@/lib/api";
import type { PublicPlan } from "./catalog";

interface StatusModel {
  id: string;
  display_name?: string;
  modality: string;
  available: boolean;
}

interface PublicStatus {
  status: string;
  version?: string;
  checked_at?: string;
  models?: StatusModel[];
}

interface DocsAnnouncement {
  id: string;
  title: string;
  body: string;
  level: string;
  pinned: boolean;
  created_at?: string;
}

function levelTone(level: string): "accent" | "warning" | "danger" {
  if (level === "critical") return "danger";
  if (level === "warning") return "warning";
  return "accent";
}

export function DocsPlansSection({
  plans,
  currency,
}: {
  plans: PublicPlan[];
  currency: string;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const [status, setStatus] = useState<PublicStatus | null>(null);
  const [announcements, setAnnouncements] = useState<DocsAnnouncement[]>([]);

  useEffect(() => {
    let active = true;
    async function load() {
      const [statusRes, annRes] = await Promise.allSettled([
        apiRequest<PublicStatus>("/api/v1/public/status"),
        apiRequest<{ data?: DocsAnnouncement[] }>("/api/v1/public/announcements"),
      ]);
      if (!active) return;
      if (statusRes.status === "fulfilled") setStatus(statusRes.value);
      if (annRes.status === "fulfilled") setAnnouncements(annRes.value.data ?? []);
    }
    void load();
    return () => {
      active = false;
    };
  }, []);

  function levelLabel(level: string): string {
    if (level === "critical") return t("docs.levelCritical");
    if (level === "warning") return t("docs.levelWarning");
    return t("docs.levelInfo");
  }

  const healthy = status?.status === "ok";
  const statusModels = status?.models ?? [];

  return (
    <div className="min-w-0 space-y-4 md:space-y-6">
      <DocsCard data-testid="docs-public-status">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <Activity className="h-4 w-4 shrink-0 text-arco-primary-6" />
            <DocsTitle>
              {t("docs.publicStatusTitle")}
            </DocsTitle>
            <Badge tone={healthy ? "healthy" : "warning"} className="text-[12px]">
              <StatusDot
                tone={healthy ? "healthy" : "warning"}
                label={healthy ? t("docs.statusOperational") : t("docs.statusDegraded")}
              />
            </Badge>
          </div>
          <div className="flex flex-wrap items-center gap-3 text-[12px] text-arco-text-3">
            {status?.version ? (
              <span>
                {t("docs.version")}: <span className="tabular-mono">{status.version}</span>
              </span>
            ) : null}
            {status?.checked_at ? (
              <span>
                {t("docs.checkedAt")}: {new Date(status.checked_at).toLocaleString()}
              </span>
            ) : null}
          </div>
        </div>
        {statusModels.length > 0 ? (
          <div className="mt-4">
            <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-arco-text-3">
              {t("docs.modelAvailability")}
            </div>
            <div className="mt-2 flex flex-wrap gap-1.5">
              {statusModels.map((model) => (
                <Badge
                  key={model.id}
                  tone={model.available ? "healthy" : "warning"}
                  className="max-w-full whitespace-normal break-words text-[12px] leading-5"
                >
                  <StatusDot
                    tone={model.available ? "healthy" : "warning"}
                    className="mr-1 shrink-0"
                  />
                  <span className="min-w-0 break-words">
                    {`${model.id} (${(model.modality || "").toUpperCase()}) · ${
                      model.available ? t("docs.available") : t("docs.unavailable")
                    }`}
                  </span>
                </Badge>
              ))}
            </div>
          </div>
        ) : null}
      </DocsCard>

      {announcements.length > 0 ? (
        <DocsCard bodyStyle={{ padding: 0 }}>
          <div className="border-b border-arco-border-2 px-4 py-4 md:px-5">
            <DocsTitle>
              {t("docs.announcementsTitle")}
            </DocsTitle>
          </div>
          <div className="divide-y divide-arco-border-2">
            {announcements.map((item) => (
              <div key={item.id} className="p-4 md:p-5">
                <div className="flex flex-wrap items-center gap-2">
                  {item.pinned ? (
                    <Badge tone="accent" className="text-[12px]">
                      {t("docs.pinned")}
                    </Badge>
                  ) : null}
                  <Badge tone={levelTone(item.level)} className="text-[12px]">
                    {levelLabel(item.level)}
                  </Badge>
                  <span className="text-[14px] font-medium text-arco-text-1">{item.title}</span>
                </div>
                <p className="m-0 mt-1.5 whitespace-pre-wrap text-[14px] text-arco-text-2">
                  {item.body}
                </p>
              </div>
            ))}
          </div>
        </DocsCard>
      ) : null}

      <section id="subscription-plans" className="min-w-0 space-y-3">
        <div className="min-w-0">
          <DocsTitle>
            {t("docs.plansTitle")}
          </DocsTitle>
          <DocsText type="secondary" className="text-[14px]">
            {t("docs.plansSubtitle")}
          </DocsText>
        </div>
        {plans.length === 0 ? (
          <DocsCard>
            <DocsEmpty title={t("docs.plansTitle")} description={t("docs.plansEmpty")} />
          </DocsCard>
        ) : (
          <DocsRow gutter={[16, 16]} align="stretch">
            {plans.map((plan) => (
              <DocsCol key={`${plan.id}-${plan.revision}`} xs={24} md={12} xl={8}>
                <DocsCard hoverable className="h-full">
                  <div className="flex min-w-0 flex-col gap-4">
                    <div>
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="text-[14px] font-medium text-arco-text-1">
                          {plan.name}
                        </span>
                        <Badge tone="accent" className="text-[12px]">
                          {tx("surface.planDays").replace("{days}", String(plan.duration_days))}
                        </Badge>
                      </div>
                      <div className="mt-2 text-[20px] font-semibold text-arco-text-1 tabular-mono">
                        {formatMicroAmount(plan.price_micro, currency)}
                      </div>
                    </div>
                    <div className="space-y-1.5 text-[14px] text-arco-text-2">
                      {plan.quota_5h_micro ? (
                        <div className="flex flex-wrap items-baseline justify-between gap-2">
                          <span>{t("docs.planWindow5h")}</span>
                          <span className="tabular-mono text-arco-text-1">
                            {formatMicroAmount(plan.quota_5h_micro, currency)}
                          </span>
                        </div>
                      ) : null}
                      {plan.quota_7d_micro ? (
                        <div className="flex flex-wrap items-baseline justify-between gap-2">
                          <span>{t("docs.planWindow7d")}</span>
                          <span className="tabular-mono text-arco-text-1">
                            {formatMicroAmount(plan.quota_7d_micro, currency)}
                          </span>
                        </div>
                      ) : null}
                      {plan.model_scope?.length ? (
                        <div className="break-words">
                          {t("docs.planScope")}:{" "}
                          <span className="tabular-mono text-arco-text-1">
                            {plan.model_scope.join(", ")}
                          </span>
                        </div>
                      ) : null}
                    </div>
                  </div>
                </DocsCard>
              </DocsCol>
            ))}
          </DocsRow>
        )}
      </section>
    </div>
  );
}
