import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Badge,
  DataTable,
  FilterBar,
  Panel,
  SkeletonBar,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { apiRequest, formatMicroAmount } from "@/lib/api";
import { parseRetailSpec } from "@/lib/retail-spec";
import { TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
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

function priceSortValue(row: PortalModelItem): number {
  if (row.billing_mode === "per_call") return row.fixed_micro;
  if (row.billing_mode === "items") return row.fixed_micro || row.input_micro_per_1m;
  return row.input_micro_per_1m;
}

export function PortalModelsSection() {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const basisLabels = {
    perCall: tx("surface.retailPerCall"),
    perUnit: tx("surface.retailPerUnit"),
  };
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

  function resetFilters() {
    setQuery("");
    setModality("all");
  }

  const columns: ColumnDef<PortalModelItem>[] = [
    {
      key: "id",
      header: t("common.modelId"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.id,
      cell: (r) => <span className="font-medium text-primary">{r.id}</span>,
    },
    {
      key: "name",
      header: t("portal.displayName"),
      sortable: true,
      sortValue: (r) => r.display_name || r.id,
      cell: (r) => <span className="text-secondary">{r.display_name || r.id}</span>,
    },
    {
      key: "modality",
      header: t("portal.modality"),
      sortable: true,
      sortValue: (r) => normalizeModality(r.modality).toUpperCase(),
      cell: (r) => <Badge className="text-[12px]">{normalizeModality(r.modality).toUpperCase()}</Badge>,
    },
    {
      key: "availability",
      header: t("portal.availability"),
      sortable: true,
      sortValue: (r) => (r.available ? t("portal.available") : t("portal.restricted")),
      cell: (r) => (
        <Badge tone={r.available ? "healthy" : "warning"} className="text-[12px]">
          {r.available ? t("portal.available") : t("portal.restricted")}
        </Badge>
      ),
    },
    {
      key: "price",
      header: `${t("portal.price")} (${currency || t("portal.credits")})`,
      sortable: true,
      sortValue: priceSortValue,
      align: "right",
      cell: (r) => {
        if (r.billing_mode === "per_call") {
          return (
            <span className="whitespace-nowrap">
              <span className="tabular-mono">{formatMicroAmount(r.fixed_micro, currency)}</span>{" "}
              <span className="text-secondary">{t("portal.perCall")}</span>
            </span>
          );
        }
        if (r.billing_mode === "items") {
          const details = parseRetailSpec(r.retail_spec_json || "", currency, basisLabels);
          if (details.length > 0) {
            return (
              <div className="flex flex-col items-end gap-0.5">
                {details.map((line, idx) => (
                  <span key={`${r.id}-${idx}`} className="whitespace-nowrap text-[12px] tabular-mono">
                    {line}
                  </span>
                ))}
              </div>
            );
          }
          return <span className="text-secondary">{t("portal.tieredItemized")}</span>;
        }
        return (
          <span className="whitespace-nowrap">
            <span className="tabular-mono">{formatMicroAmount(r.input_micro_per_1m, currency)}</span>
            <span className="text-tertiary"> / </span>
            <span className="tabular-mono">{formatMicroAmount(r.output_micro_per_1m, currency)}</span>{" "}
            <span className="text-secondary">{t("portal.per1m")}</span>
          </span>
        );
      },
    },
  ];

  return (
    <div data-testid="portal-models-section" className="space-y-6">
      <header className="flex flex-wrap items-center gap-2">
        <h1 className="text-[24px] font-semibold tracking-[-0.02em] text-primary">{t("portal.modelsPricing")}</h1>
        {tierName ? (
          <Badge tone="accent" className="text-[12px]">
            {t("portal.tierLabel")}: {tierName}
          </Badge>
        ) : null}
      </header>

      <Panel className="p-5">
        <div className="space-y-4">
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
              framed={false}
              enableColumnToggle
              pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
              onResetFilters={resetFilters}
              hasActiveFilters={query.trim() !== "" || modality !== "all"}
            />
          )}
        </div>
      </Panel>
    </div>
  );
}
