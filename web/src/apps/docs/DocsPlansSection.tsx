import { Activity } from "lucide-react";
import { useEffect, useState } from "react";
import { Badge, Button, EmptyState, Panel, PanelHeader, StatusDot } from "@/components/ui";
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
  onOpenConsole,
}: {
  plans: PublicPlan[];
  currency: string;
  onOpenConsole: () => void;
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
    <div className="space-y-6">
      <Panel data-testid="docs-public-status" className="p-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <Activity className="h-4 w-4 text-accent" />
            <h2 className="text-[16px] font-semibold text-primary">{t("docs.publicStatusTitle")}</h2>
            <Badge tone={healthy ? "healthy" : "warning"} className="text-[12px]">
              <StatusDot
                tone={healthy ? "healthy" : "warning"}
                label={healthy ? t("docs.statusOperational") : t("docs.statusDegraded")}
              />
            </Badge>
          </div>
          <div className="flex flex-wrap items-center gap-3 text-[12px] text-tertiary">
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
            <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-tertiary">
              {t("docs.modelAvailability")}
            </div>
            <div className="mt-2 flex flex-wrap gap-1.5">
              {statusModels.map((model) => (
                <Badge
                  key={model.id}
                  tone={model.available ? "healthy" : "warning"}
                  className="max-w-full whitespace-normal text-[12px]"
                >
                  <StatusDot
                    tone={model.available ? "healthy" : "warning"}
                    label={`${model.id} (${(model.modality || "").toUpperCase()}) · ${
                      model.available ? t("docs.available") : t("docs.unavailable")
                    }`}
                  />
                </Badge>
              ))}
            </div>
          </div>
        ) : null}
      </Panel>

      {announcements.length > 0 ? (
        <Panel>
          <PanelHeader
            title={<h2 className="text-[16px] font-semibold text-primary">{t("docs.announcementsTitle")}</h2>}
          />
          <div className="divide-y divide-hairline">
            {announcements.map((item) => (
              <div key={item.id} className="p-5">
                <div className="flex flex-wrap items-center gap-2">
                  {item.pinned ? (
                    <Badge tone="accent" className="text-[12px]">{t("docs.pinned")}</Badge>
                  ) : null}
                  <Badge tone={levelTone(item.level)} className="text-[12px]">
                    {levelLabel(item.level)}
                  </Badge>
                  <span className="text-[14px] font-medium text-primary">{item.title}</span>
                </div>
                <p className="mt-1.5 whitespace-pre-wrap text-[14px] text-secondary">{item.body}</p>
              </div>
            ))}
          </div>
        </Panel>
      ) : null}

      {plans.length === 0 ? (
        <EmptyState title={t("docs.plansTitle")} description={t("docs.plansEmpty")} />
      ) : (
        <Panel id="subscription-plans">
          <PanelHeader
            title={<h2 className="text-[16px] font-semibold text-primary">{t("docs.plansTitle")}</h2>}
            subtitle={t("docs.plansSubtitle")}
          />
          <div className="grid grid-cols-1 gap-4 p-5 md:grid-cols-3">
            {plans.map((plan) => (
              <div
                key={`${plan.id}-${plan.revision}`}
                className="flex flex-col justify-between gap-4 rounded-control border border-hairline bg-canvas p-5"
              >
                <div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[14px] font-medium text-primary">{plan.name}</span>
                    <Badge tone="accent" className="text-[12px]">
                      {tx("surface.planDays").replace("{days}", String(plan.duration_days))}
                    </Badge>
                  </div>
                  <div className="mt-2 text-[20px] font-semibold text-primary tabular-mono">
                    {formatMicroAmount(plan.price_micro, currency)}
                  </div>
                  <div className="mt-2 space-y-1 text-[14px] text-secondary">
                    {plan.quota_5h_micro ? (
                      <div>
                        {t("docs.planWindow5h")}:{" "}
                        <span className="tabular-mono text-primary">
                          {formatMicroAmount(plan.quota_5h_micro, currency)}
                        </span>
                      </div>
                    ) : null}
                    {plan.quota_7d_micro ? (
                      <div>
                        {t("docs.planWindow7d")}:{" "}
                        <span className="tabular-mono text-primary">
                          {formatMicroAmount(plan.quota_7d_micro, currency)}
                        </span>
                      </div>
                    ) : null}
                    {plan.model_scope?.length ? (
                      <div className="truncate">
                        {t("docs.planScope")}:{" "}
                        <span className="tabular-mono text-primary">{plan.model_scope.join(", ")}</span>
                      </div>
                    ) : null}
                  </div>
                </div>
                <Button variant="secondary" onClick={onOpenConsole}>
                  {t("common.openConsole")}
                </Button>
              </div>
            ))}
          </div>
        </Panel>
      )}
    </div>
  );
}
