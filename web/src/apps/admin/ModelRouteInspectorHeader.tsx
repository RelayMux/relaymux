import { Badge, MetricStrip, ModelVendorIcon } from "@/components/ui";
import { adminEnumLabel, adminModalityLabel } from "./adminEnums";
import type { AdminMessageKey } from "./i18n";
import type { AdminModel } from "./types";

export function ModelRouteInspectorHeader({
  model,
  routeCount,
  retailSummary,
  currency,
  ta,
}: {
  model: AdminModel;
  routeCount: number;
  retailSummary: string;
  currency: string;
  ta: (key: AdminMessageKey) => string;
}) {
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2.5 rounded-xl border border-border bg-surface px-3.5 py-2.5">
        <ModelVendorIcon modelId={model.id} displayName={model.display_name} size="md" />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <code className="break-all text-[13px] font-semibold text-fg tabular-mono">{model.id}</code>
            <Badge>{adminModalityLabel(ta, model.modality)}</Badge>
          </div>
          {model.display_name && model.display_name !== model.id ? (
            <div className="mt-0.5 truncate text-[12px] text-fg-2">{model.display_name}</div>
          ) : null}
        </div>
        <div className="text-right text-[12px] text-fg-2 tabular-mono">
          {retailSummary} · {currency || ta("currencyUnset")}
        </div>
      </div>

      <MetricStrip
        compact
        items={[
          {
            label: ta("modelsMetricRoutingPolicy"),
            value: model.sticky_enabled
              ? `${adminEnumLabel(ta, model.routing_strategy)}${ta("routingStickySuffix")}`
              : adminEnumLabel(ta, model.routing_strategy),
          },
          { label: ta("modelsMetricAttachedRoutes"), value: `${routeCount}` },
          { label: ta("modelsMetricAccessMode"), value: adminEnumLabel(ta, model.access_mode) },
          { label: ta("modelsMetricBillingMode"), value: adminEnumLabel(ta, model.billing_mode) },
        ]}
      />
    </div>
  );
}
