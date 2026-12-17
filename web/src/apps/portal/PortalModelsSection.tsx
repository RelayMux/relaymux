import {
  Badge,
  DataTable,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { formatMicroAmount } from "@/lib/api";
import { parseRetailSpec } from "@/lib/retail-spec";
import type { PortalPublicModel } from "./types";

export function PortalModelsSection({
  models,
  currency,
}: {
  models: PortalPublicModel[];
  currency: string;
}) {
  const { t } = useI18n();

  const columns: ColumnDef<PortalPublicModel>[] = [
    {
      key: "id",
      header: "Model ID",
      mono: true,
      cell: (r) => <span className="font-medium text-primary">{r.id}</span>,
    },
    {
      key: "name",
      header: t("portal.displayName"),
      cell: (r) => <span className="text-secondary">{r.display_name || r.id}</span>,
    },
    {
      key: "modality",
      header: "Modality",
      cell: (r) => <Badge>{r.modality.toUpperCase()}</Badge>,
    },
    {
      key: "price",
      header: `Price (${currency || "Credits"})`,
      mono: true,
      align: "right",
      cell: (r) => {
        if (r.billing_mode === "per_call") {
          return `${formatMicroAmount(r.fixed_micro, currency)} / call`;
        }
        if (r.billing_mode === "items") {
          const details = parseRetailSpec(r.retail_spec_json || "", currency);
          if (details.length > 0) {
            return (
              <div className="flex flex-col items-end gap-0.5">
                {details.map((line, idx) => (
                  <span key={`${r.id}-${idx}`} className="whitespace-nowrap">
                    {line}
                  </span>
                ))}
              </div>
            );
          }
          return "Tiered / Itemized";
        }
        return `${formatMicroAmount(r.input_micro_per_1m, currency)} / ${formatMicroAmount(r.output_micro_per_1m, currency)} per 1M`;
      },
    },
  ];

  return (
    <Panel>
      <PanelHeader title={t("portal.modelsPricing")} />
      <div className="p-3">
        <DataTable
          columns={columns}
          rows={models}
          rowKey={(r) => r.id}
          emptyMessage={t("portal.noModels")}
          className="border-0"
        />
      </div>
    </Panel>
  );
}
