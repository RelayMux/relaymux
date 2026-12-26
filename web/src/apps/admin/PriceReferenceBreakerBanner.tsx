import { AlertTriangle } from "lucide-react";
import { useState } from "react";
import { Badge, Button, Input } from "@/components/ui";
import type { AdminMessageKey } from "./i18n";
import type { ReferenceBreakerAlert, ReferenceSourceSummary } from "./types-reference-sync";

function alertKindLabel(kind: string, ta: (key: AdminMessageKey) => string): string {
  switch (kind) {
    case "price_spike":
      return ta("refSyncAlertPriceSpike");
    case "non_positive_price":
      return ta("refSyncAlertNonPositive");
    case "coverage_drop":
      return ta("refSyncAlertCoverageDrop");
    default:
      return kind;
  }
}

function sourceDisplayName(source: ReferenceSourceSummary, ta: (key: AdminMessageKey) => string): string {
  if (source.id === "openai-standard" || source.official) return ta("priceReferenceOpenAI");
  if (source.id === "litellm-discovery") return ta("priceReferenceLiteLLM");
  return source.id;
}

function renderAlertRow(alert: ReferenceBreakerAlert, index: number, ta: (key: AdminMessageKey) => string) {
  return (
    <li key={`${alert.kind}-${alert.model ?? ""}-${alert.meter ?? ""}-${index}`} className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 text-xs">
      <Badge tone="warning" className="shrink-0">
        {alertKindLabel(alert.kind, ta)}
      </Badge>
      {alert.model ? <span className="font-medium text-fg tabular-mono">{alert.model}</span> : null}
      {alert.meter ? <span className="text-fg-2 tabular-mono">{alert.meter}</span> : null}
      {alert.previous || alert.candidate ? (
        <span className="text-fg-2 tabular-mono">
          {alert.previous || "—"} → {alert.candidate || "—"}
        </span>
      ) : null}
      {alert.message ? <span className="break-words text-fg-2">{alert.message}</span> : null}
    </li>
  );
}

export function PriceReferenceBreakerBanner({
  sources,
  busy,
  ta,
  onAction,
}: {
  sources: ReferenceSourceSummary[];
  busy: boolean;
  ta: (key: AdminMessageKey) => string;
  onAction: (action: "release" | "dismiss", sourceId: string, versionId: string, reason: string) => Promise<void>;
}) {
  const [reasons, setReasons] = useState<Record<string, string>>({});
  const tripped = sources.filter(
    (src) => src.state.breaker_status === "tripped" && Boolean(src.state.pending_version_id),
  );

  if (tripped.length === 0) return null;

  return (
    <section
      role="alert"
      data-testid="price-ref-breaker-banner"
      className="space-y-3 rounded-lg border border-warning bg-warning-bg px-4 py-3 text-fg"
    >
      <div className="flex items-start gap-2.5">
        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning-fg" aria-hidden="true" />
        <div className="min-w-0 space-y-0.5">
          <h3 className="text-sm font-semibold text-warning-fg">{ta("refSyncBreakerBannerTitle")}</h3>
          <p className="text-xs text-fg-2">{ta("refSyncBreakerBannerDesc")}</p>
        </div>
      </div>

      <div className="space-y-3">
        {tripped.map((source) => {
          const pendingVersionId = source.state.pending_version_id ?? "";
          const alerts = source.state.breaker_alerts ?? [];
          const reason = reasons[source.id] ?? "";
          const inlineAlerts = alerts.slice(0, 5);
          const extraAlerts = alerts.slice(5);

          async function handle(action: "release" | "dismiss") {
            const trimmed = reason.trim();
            if (!trimmed || !pendingVersionId) return;
            await onAction(action, source.id, pendingVersionId, trimmed);
            setReasons((prev) => ({ ...prev, [source.id]: "" }));
          }

          return (
            <div
              key={source.id}
              data-testid={`price-ref-breaker-source-${source.id}`}
              className="space-y-2.5 rounded-md border border-border bg-card p-3"
            >
              <div className="flex flex-wrap items-center gap-2 text-xs">
                <span className="font-semibold text-fg">
                  {ta("refSyncBreakerSourceLabel")}: {sourceDisplayName(source, ta)}
                </span>
                <span className="text-fg-2 tabular-mono">
                  {ta("refSyncBreakerVersionLabel")}: {pendingVersionId}
                </span>
                <Badge tone="warning" className="tabular-mono">
                  {ta("refSyncBreakerAlertsCount").replace("{count}", String(alerts.length))}
                </Badge>
              </div>

              {source.state.breaker_reason ? (
                <p className="break-words text-xs text-negative-fg">{source.state.breaker_reason}</p>
              ) : null}

              {inlineAlerts.length > 0 ? (
                <ul className="space-y-1.5 border-t border-border pt-2">
                  {inlineAlerts.map((alert, idx) => renderAlertRow(alert, idx, ta))}
                </ul>
              ) : null}

              {extraAlerts.length > 0 ? (
                <details className="text-xs">
                  <summary className="cursor-pointer text-fg-2 hover:text-fg">
                    +{extraAlerts.length}
                  </summary>
                  <ul className="mt-1.5 space-y-1.5">
                    {extraAlerts.map((alert, idx) => renderAlertRow(alert, idx + 5, ta))}
                  </ul>
                </details>
              ) : null}

              <div className="flex flex-wrap items-end gap-2 border-t border-border pt-2.5">
                <div className="min-w-[200px] flex-1">
                  <Input
                    id={`breaker-reason-${source.id}`}
                    label={ta("refSyncBreakerReasonLabel")}
                    placeholder={ta("refSyncBreakerReasonPlaceholder")}
                    value={reason}
                    maxLength={256}
                    onChange={(event) => setReasons((prev) => ({ ...prev, [source.id]: event.target.value }))}
                  />
                </div>
                <Button
                  type="button"
                  size="sm"
                  variant="primary"
                  data-testid="price-ref-breaker-release"
                  disabled={busy || !reason.trim()}
                  onClick={() => void handle("release")}
                >
                  {ta("refSyncBreakerReleaseBtn")}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  data-testid="price-ref-breaker-dismiss"
                  disabled={busy || !reason.trim()}
                  onClick={() => void handle("dismiss")}
                >
                  {ta("refSyncBreakerDismissBtn")}
                </Button>
              </div>
            </div>
          );
        })}
      </div>
    </section>
  );
}
