import { X } from "lucide-react";
import { Badge, Button } from "@/components/ui";
import { useAdminCatalogText } from "./catalogText";
import type { AdminMessageKey } from "./i18n";
import type { ReasoningDisableProbeResult } from "./types";

function verdictPresentation(verdict: ReasoningDisableProbeResult["verdict"]) {
  switch (verdict) {
    case "ok":
      return { tone: "healthy" as const, key: "probeReasoningVerdictOk" as const };
    case "ignored":
      return { tone: "warning" as const, key: "probeReasoningVerdictIgnored" as const };
    case "rejected":
      return { tone: "danger" as const, key: "probeReasoningVerdictRejected" as const };
    default:
      return { tone: "danger" as const, key: "probeReasoningVerdictError" as const };
  }
}

export function ReasoningDisableProbePanel({
  results,
  error,
  ta,
  onDismiss,
}: {
  results: ReasoningDisableProbeResult[] | null;
  error: string;
  ta: (key: AdminMessageKey) => string;
  onDismiss: () => void;
}) {
  const tc = useAdminCatalogText();
  if (!error && results === null) return null;

  return (
    <section
      className="space-y-2.5 rounded-xl border border-border bg-bg p-3.5"
      data-testid="reasoning-disable-probe-panel"
    >
      <div className="flex items-center justify-between gap-2">
        <h3 className="m-0 text-[13px] font-semibold text-fg">{tc("probeReasoningDisableTitle")}</h3>
        <Button type="button" size="icon" variant="ghost" onClick={onDismiss} aria-label={ta("cancel")}>
          <X className="h-3.5 w-3.5 text-fg-2" />
        </Button>
      </div>

      {error ? (
        <div role="alert" className="rounded-md bg-negative-bg px-3 py-2 text-[12px] text-negative-fg">
          {error}
        </div>
      ) : null}

      {results && results.length === 0 ? (
        <p className="m-0 text-[12px] text-fg-2">{tc("probeReasoningDisableEmpty")}</p>
      ) : null}

      {results && results.length > 0 ? (
        <div className="space-y-2">
          {results.map((item) => {
            const badge = verdictPresentation(item.verdict);
            return (
              <div
                key={item.route_id}
                className="space-y-1.5 rounded-lg border border-border bg-card p-3 text-[12px]"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0">
                    <span className="font-medium text-fg">{item.provider_name}</span>
                    <span className="mx-1.5 text-fg-3">·</span>
                    <span className="text-fg-2 tabular-mono">{item.upstream_model}</span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge tone="neutral" className="tabular-mono">
                      {item.protocol}
                      {item.dialect ? `/${item.dialect}` : ""}
                    </Badge>
                    <Badge tone={badge.tone}>{tc(badge.key)}</Badge>
                  </div>
                </div>

                <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-fg-2 tabular-mono">
                  <span>HTTP {item.status_code || "-"}</span>
                  <span>
                    {tc("probeReasoningMetaTokens")
                      .replace("{reasoning}", String(item.reasoning_tokens))
                      .replace("{output}", String(item.output_tokens))
                      .replace("{ms}", String(item.latency_ms))}
                  </span>
                  {item.content_preview ? (
                    <span className="truncate text-fg">&ldquo;{item.content_preview}&rdquo;</span>
                  ) : null}
                </div>

                {item.verdict === "ignored" ? (
                  <p className="m-0 text-warning-fg">{tc("probeReasoningIgnoredHint")}</p>
                ) : null}
                {item.verdict === "rejected" ? (
                  <p className="m-0 text-negative-fg">
                    {tc("probeReasoningRejectedHint")}
                    {item.error ? ` (${item.error})` : ""}
                  </p>
                ) : null}
                {item.verdict === "error" && item.error ? (
                  <p className="m-0 text-negative-fg">{item.error}</p>
                ) : null}
              </div>
            );
          })}
        </div>
      ) : null}
    </section>
  );
}
