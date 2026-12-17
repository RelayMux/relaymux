import { Activity } from "lucide-react";
import { useEffect, useState } from "react";
import { Badge, Button, EmptyState, Panel, PanelHeader, StatusDot } from "@/components/ui";
import { useI18n } from "@/i18n";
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
    <div className="space-y-5">
      <Panel data-testid="docs-public-status" className="p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <Activity className="h-4 w-4 text-accent" />
            <h2 className="text-[14px] font-medium text-primary">{t("docs.publicStatusTitle")}</h2>
            <Badge tone={healthy ? "healthy" : "warning"}>
              <StatusDot
                tone={healthy ? "healthy" : "warning"}
                label={healthy ? t("docs.statusOperational") : t("docs.statusDegraded")}
              />
            </Badge>
          </div>
          <div className="flex flex-wrap items-center gap-3 text-[11px] text-tertiary tabular-mono">
            {status?.version ? <span>{t("docs.version")}: {status.version}</span> : null}
            {status?.checked_at ? (
              <span>{t("docs.checkedAt")}: {new Date(status.checked_at).toLocaleString()}</span>
            ) : null}
          </div>
        </div>
        {statusModels.length > 0 ? (
          <div className="mt-3">
            <div className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
              {t("docs.modelAvailability")}
            </div>
            <div className="mt-2 flex flex-wrap gap-1.5">
              {statusModels.map((model) => (
                <Badge key={model.id} tone={model.available ? "healthy" : "warning"} className="max-w-full whitespace-normal">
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
          <PanelHeader title={t("docs.announcementsTitle")} />
          <div className="divide-y divide-hairline">
            {announcements.map((item) => (
              <div key={item.id} className="p-4">
                <div className="flex flex-wrap items-center gap-2">
                  {item.pinned ? <Badge tone="accent">{t("docs.pinned")}</Badge> : null}
                  <Badge tone={levelTone(item.level)} title={levelLabel(item.level)}>
                    {item.level}
                  </Badge>
                  <span className="text-[13px] font-medium text-primary">{item.title}</span>
                </div>
                <p className="mt-1 whitespace-pre-wrap text-[12px] text-secondary">{item.body}</p>
              </div>
            ))}
          </div>
        </Panel>
      ) : null}

      {plans.length === 0 ? (
        <EmptyState title={t("docs.plansTitle")} description={t("docs.plansEmpty")} />
      ) : (
        <Panel id="subscription-plans">
          <PanelHeader title={t("docs.plansTitle")} subtitle={t("docs.plansSubtitle")} />
          <div className="grid grid-cols-1 gap-4 p-4 md:grid-cols-3">
            {plans.map((plan) => (
              <div
                key={`${plan.id}-${plan.revision}`}
                className="flex flex-col justify-between gap-3 rounded-control border border-hairline bg-canvas p-4"
              >
                <div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[14px] font-medium text-primary">{plan.name}</span>
                    <Badge tone="accent" className="tabular-mono">{plan.duration_days}d</Badge>
                  </div>
                  <div className="mt-2 text-[20px] font-semibold text-primary tabular-mono">
                    {formatMicroAmount(plan.price_micro, currency)}
                  </div>
                  <div className="mt-2 space-y-1 text-[12px] text-secondary tabular-mono">
                    {plan.quota_5h_micro ? (
                      <div>{t("docs.planWindow5h")}: {formatMicroAmount(plan.quota_5h_micro, currency)}</div>
                    ) : null}
                    {plan.quota_7d_micro ? (
                      <div>{t("docs.planWindow7d")}: {formatMicroAmount(plan.quota_7d_micro, currency)}</div>
                    ) : null}
                    {plan.model_scope?.length ? (
                      <div className="truncate">{t("docs.planScope")}: {plan.model_scope.join(", ")}</div>
                    ) : null}
                  </div>
                </div>
                <Button variant="secondary" size="sm" onClick={onOpenConsole}>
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
