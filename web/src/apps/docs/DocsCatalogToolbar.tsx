import { Search } from "lucide-react";
import { Input } from "@/components/ui";
import {
  DocsCol,
  DocsRadio,
  DocsRadioGroup,
  DocsRow,
} from "@/components/ui/docs-layout";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { useI18n } from "@/i18n";
import type { CatalogView, PriceUnit } from "./m6-types";

const MODALITY_OPTIONS = [
  { value: "all", labelKey: "common.all" },
  { value: "LLM", labelKey: null },
  { value: "Image", labelKey: null },
  { value: "Video", labelKey: null },
  { value: "Audio", labelKey: null },
  { value: "Embedding", labelKey: null },
] as const;

export function DocsCatalogToolbar({
  query,
  onQueryChange,
  modality,
  onModalityChange,
  view,
  onViewChange,
  priceUnit,
  onPriceUnitChange,
  searchPlaceholder,
}: {
  query: string;
  onQueryChange: (value: string) => void;
  modality: string;
  onModalityChange: (value: string) => void;
  view: CatalogView;
  onViewChange: (value: CatalogView) => void;
  priceUnit: PriceUnit;
  onPriceUnitChange: (value: PriceUnit) => void;
  searchPlaceholder: string;
}) {
  const { t } = useI18n();

  return (
    <DocsRow gutter={[12, 12]} align="center">
      <DocsCol xs={24} md={10} xl={9}>
        <Input
          value={query}
          onChange={(event) => onQueryChange(event.target.value)}
          placeholder={searchPlaceholder}
          aria-label={searchPlaceholder}
          leadingIcon={<Search className="h-3.5 w-3.5" />}
          containerClassName="min-w-0"
          data-testid="docs-filter-query"
        />
      </DocsCol>

      <DocsCol xs={24} sm={12} md={5} xl={4}>
        <Select
          value={modality}
          onChange={onModalityChange}
          aria-label={t("common.modality")}
          className="w-full min-w-0"
          data-testid="docs-modality-select"
        >
          {MODALITY_OPTIONS.map((option) => (
            <SelectOption key={option.value} value={option.value}>
              {option.labelKey ? t(option.labelKey) : option.value}
            </SelectOption>
          ))}
        </Select>
      </DocsCol>

      <DocsCol xs={12} md={5} xl={5}>
        <div
          role="group"
          aria-label={t("docs.viewMode")}
          className="flex min-w-0 items-center md:justify-end"
        >
          <DocsRadioGroup
            type="button"
            value={view}
            onChange={(value) => onViewChange(value as CatalogView)}
          >
            <DocsRadio
              value="table"
              data-testid="docs-view-table"
              aria-pressed={view === "table"}
            >
              {t("docs.viewTable")}
            </DocsRadio>
            <DocsRadio
              value="cards"
              data-testid="docs-view-cards"
              aria-pressed={view === "cards"}
            >
              {t("docs.viewCards")}
            </DocsRadio>
          </DocsRadioGroup>
        </div>
      </DocsCol>

      <DocsCol xs={12} md={4} xl={6}>
        <div
          role="group"
          aria-label={t("docs.priceUnit")}
          className="flex min-w-0 items-center md:justify-end"
        >
          <DocsRadioGroup
            type="button"
            value={priceUnit}
            onChange={(value) => onPriceUnitChange(value as PriceUnit)}
          >
            <DocsRadio
              value="1m"
              data-testid="docs-unit-1m"
              aria-pressed={priceUnit === "1m"}
            >
              /1M
            </DocsRadio>
            <DocsRadio
              value="1k"
              data-testid="docs-unit-1k"
              aria-pressed={priceUnit === "1k"}
            >
              /1K
            </DocsRadio>
          </DocsRadioGroup>
        </div>
      </DocsCol>
    </DocsRow>
  );
}
