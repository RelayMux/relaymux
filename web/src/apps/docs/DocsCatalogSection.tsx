import { useMemo, useState } from "react";
import {
  Badge,
  DataTable,
  EmptyState,
  FilterBar,
  Panel,
  SkeletonBar,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { formatMicroAmount } from "@/lib/api";
import { parseRetailSpec } from "@/lib/retail-spec";
import type { CatalogRow } from "./catalog";

const PAGE_SIZE_OPTIONS = [20, 50, 100];

function priceSortValue(row: CatalogRow): number {
  if (row.billingMode === "per_call") return row.fixedMicro;
  if (row.billingMode === "items") return row.fixedMicro || row.inputMicroPer1m;
  return row.inputMicroPer1m;
}

export function DocsCatalogSection({
  models,
  loading,
  currency,
  selectedId,
  emptyDescription,
  onSelectModel,
}: {
  models: CatalogRow[];
  loading: boolean;
  currency: string;
  selectedId: string;
  emptyDescription: string;
  onSelectModel: (id: string) => void;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const basisLabels = {
    perCall: tx("surface.retailPerCall"),
    perUnit: tx("surface.retailPerUnit"),
  };
  const [modality, setModality] = useState("all");
  const [query, setQuery] = useState("");

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return models.filter((m) => {
      const matchModality = modality === "all" || m.modality === modality;
      const matchQuery =
        !q ||
        m.id.toLowerCase().includes(q) ||
        m.displayName.toLowerCase().includes(q) ||
        m.endpoint.toLowerCase().includes(q) ||
        m.capabilities.some((cap) => tx(cap).toLowerCase().includes(q));
      return matchModality && matchQuery;
    });
  }, [models, modality, query, tx]);

  function resetFilters() {
    setQuery("");
    setModality("all");
  }

  const columns: ColumnDef<CatalogRow>[] = [
    {
      key: "id",
      header: t("common.modelId"),
      sortable: true,
      sortValue: (row) => row.id,
      cell: (row) => (
        <div className="flex flex-col gap-0.5">
          <span className="font-medium text-primary tabular-mono">{row.id}</span>
          {row.displayName && row.displayName !== row.id ? (
            <span className="text-[12px] text-secondary">{row.displayName}</span>
          ) : null}
        </div>
      ),
    },
    {
      key: "modality",
      header: t("common.modality"),
      sortable: true,
      sortValue: (row) => row.modality,
      cell: (row) => <Badge className="text-[12px]">{row.modality}</Badge>,
    },
    {
      key: "endpoint",
      header: t("docs.endpoint"),
      sortable: true,
      sortValue: (row) => row.endpoint,
      cell: (row) => <span className="whitespace-nowrap text-[12px] text-secondary tabular-mono">{row.endpoint}</span>,
    },
    {
      key: "price",
      header: currency ? `${t("docs.price")} (${currency})` : t("docs.priceCredits"),
      sortable: true,
      sortValue: priceSortValue,
      align: "right",
      cell: (row) => {
        const details = parseRetailSpec(row.retailSpecJson, currency, basisLabels);
        const title = details.length > 0 ? details.join(" · ") : undefined;
        if (details.length > 1) {
          return (
            <div className="flex flex-col items-end gap-0.5" title={title}>
              {details.map((line, idx) => (
                <span key={`${row.id}-${idx}`} className="whitespace-nowrap text-[12px] tabular-mono text-primary">
                  {line}
                </span>
              ))}
            </div>
          );
        }
        if (row.billingMode === "per_call") {
          return (
            <span className="whitespace-nowrap" title={title}>
              <span className="tabular-mono">{formatMicroAmount(row.fixedMicro, currency)}</span>{" "}
              <span className="text-secondary">{t("portal.perCall")}</span>
            </span>
          );
        }
        if (row.billingMode === "items") {
          return details.length > 0 ? (
            <span className="whitespace-nowrap text-[12px] tabular-mono text-primary" title={title}>
              {details[0]}
            </span>
          ) : (
            <span className="text-secondary">{t("portal.tieredItemized")}</span>
          );
        }
        return (
          <span className="whitespace-nowrap" title={title}>
            <span className="tabular-mono">{formatMicroAmount(row.inputMicroPer1m, currency)}</span>
            <span className="text-tertiary"> / </span>
            <span className="tabular-mono">{formatMicroAmount(row.outputMicroPer1m, currency)}</span>{" "}
            <span className="text-secondary">{t("portal.per1m")}</span>
          </span>
        );
      },
    },
    {
      key: "capabilities",
      header: t("docs.capabilities"),
      sortable: true,
      sortValue: (row) => row.capabilities.map((cap) => tx(cap)).join(", "),
      cell: (row) => (
        <div className="flex flex-wrap gap-1">
          {row.capabilities.map((cap) => (
            <Badge key={cap} tone="neutral" className="text-[12px]">
              {tx(cap)}
            </Badge>
          ))}
        </div>
      ),
    },
  ];

  if (loading) {
    return (
      <Panel className="space-y-3 p-5">
        <SkeletonBar className="h-5 w-1/3" />
        <SkeletonBar className="h-9 w-full" />
        <SkeletonBar className="h-9 w-full" />
      </Panel>
    );
  }

  if (models.length === 0) {
    return <EmptyState title={t("docs.emptyCatalog")} description={emptyDescription} />;
  }

  return (
    <div id="catalog-table" className="min-w-0 space-y-6">
      <Panel className="p-5">
        <FilterBar
          query={query}
          onQueryChange={setQuery}
          placeholder={t("docs.filterModels")}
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
      </Panel>
      <DataTable
        columns={columns}
        rows={filtered}
        rowKey={(row) => row.id}
        selectedKey={selectedId}
        onRowSelect={(row) => onSelectModel(row.id)}
        emptyMessage={t("docs.noMatchingModels")}
        enableColumnToggle
        pageSizeOptions={PAGE_SIZE_OPTIONS}
        onResetFilters={resetFilters}
        hasActiveFilters={query.trim() !== "" || modality !== "all"}
      />
    </div>
  );
}
