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
import type { CatalogRow } from "./catalog";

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
        m.capabilities.some((cap) => cap.toLowerCase().includes(q));
      return matchModality && matchQuery;
    });
  }, [models, modality, query]);

  const columns: ColumnDef<CatalogRow>[] = [
    {
      key: "id",
      header: "Model ID",
      mono: true,
      cell: (row) => <span className="font-medium text-primary">{row.id}</span>,
    },
    {
      key: "modality",
      header: "Modality",
      cell: (row) => <Badge>{row.modality}</Badge>,
    },
    {
      key: "endpoint",
      header: "Endpoint",
      mono: true,
      cell: (row) => <span className="text-[12px] text-secondary">{row.endpoint}</span>,
    },
    {
      key: "price",
      header: currency ? `Price (${currency})` : "Price (Credits)",
      mono: true,
      align: "right",
      cell: (row) => (
        <div className="flex flex-col items-end gap-0.5" title={row.priceLabel}>
          {row.priceDetails && row.priceDetails.length > 1 ? (
            row.priceDetails.map((line, idx) => (
              <span key={`${row.id}-${idx}`} className="whitespace-nowrap text-[12px] text-primary">
                {line}
              </span>
            ))
          ) : (
            <span className="whitespace-nowrap">{row.priceLabel}</span>
          )}
        </div>
      ),
    },
    {
      key: "capabilities",
      header: "Capabilities",
      cell: (row) => (
        <div className="flex flex-wrap gap-1">
          {row.capabilities.map((cap) => (
            <Badge key={cap} tone="neutral">
              {cap}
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
    <div id="catalog-table" className="min-w-0 space-y-3">
      <Panel className="p-3.5">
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
        emptyMessage="No models match the active filter."
      />
    </div>
  );
}
