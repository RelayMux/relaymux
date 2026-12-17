import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Badge,
  DataTable,
  FilterBar,
  Panel,
  PanelHeader,
  SkeletonBar,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { apiRequest, formatMicroAmount } from "@/lib/api";
import { parseRetailSpec } from "@/lib/retail-spec";
import type { PortalModelItem } from "./types";

function normalizeModality(raw: string): string {
  switch (raw.toLowerCase()) {
    case "image":
      return "Image";
    case "video":
      return "Video";
    case "audio":
      return "Audio";
    case "embedding":
      return "Embedding";
    default:
      return "LLM";
  }
}

export function PortalModelsSection() {
  const { t } = useI18n();
  const [items, setItems] = useState<PortalModelItem[]>([]);
  const [tierName, setTierName] = useState("");
  const [currency, setCurrency] = useState("");
  const [loading, setLoading] = useState(true);
  const [modality, setModality] = useState("all");
  const [query, setQuery] = useState("");
  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await apiRequest<{
        base_currency?: string;
        tier_name?: string;
        data?: PortalModelItem[];
      }>("/api/v1/portal/models");
      setCurrency(res.base_currency ?? "");
      setTierName(res.tier_name ?? "");
      setItems(res.data ?? []);
    } catch {
      setItems([]);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return items.filter((m) => {
      const mod = normalizeModality(m.modality);
      const matchModality = modality === "all" || mod === modality;
      const matchQuery =
        !q ||
        m.id.toLowerCase().includes(q) ||
        (m.display_name || "").toLowerCase().includes(q) ||
        mod.toLowerCase().includes(q);
      return matchModality && matchQuery;
    });
  }, [items, modality, query]);

  const columns: ColumnDef<PortalModelItem>[] = [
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
      header: t("portal.modality"),
      cell: (r) => <Badge>{normalizeModality(r.modality).toUpperCase()}</Badge>,
    },
    {
      key: "availability",
      header: t("portal.availability"),
      cell: (r) => (
        <Badge tone={r.available ? "healthy" : "warning"}>
          {r.available ? t("portal.available") : t("portal.restricted")}
        </Badge>
      ),
    },
    {
      key: "price",
      header: `${t("portal.price")} (${currency || "Credits"})`,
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
    <div data-testid="portal-models-section" className="space-y-4">
      <Panel>
        <PanelHeader
          title={
            <div className="flex flex-wrap items-center gap-2">
              <span>{t("portal.modelsPricing")}</span>
              {tierName ? (
                <Badge tone="accent">
                  {t("portal.tierLabel")}: {tierName}
                </Badge>
              ) : null}
            </div>
          }
        />
        <div className="space-y-3 p-3">
          <FilterBar
            query={query}
            onQueryChange={setQuery}
            placeholder={t("portal.searchModels")}
            activeValue={modality}
            onValueChange={setModality}
            options={[
              { value: "all", label: t("common.all") },
              { value: "LLM", label: "LLM" },
              { value: "Image", label: "Image" },
              { value: "Video", label: "Video" },
              { value: "Audio", label: "Audio" },
              { value: "Embedding", label: "Embedding" },
            ]}
          />
          {loading && items.length === 0 ? (
            <SkeletonBar className="h-32 w-full" />
          ) : (
            <DataTable
              columns={columns}
              rows={filtered}
              rowKey={(r) => r.id}
              emptyMessage={items.length === 0 ? t("portal.noModels") : t("portal.noMatchingModels")}
              className="border-0"
            />
          )}
        </div>
      </Panel>
    </div>
  );
}
