import { List, Search, SlidersHorizontal, Table2 } from "lucide-react";
import { useId, useMemo, useState, type ReactNode } from "react";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { cn } from "@/lib/cn";
import { Button } from "./button";
import { DataTable, type ColumnDef, type DataTableSort } from "./data-table";
import { Drawer } from "./drawer";
import { Select, SelectOption } from "./form-controls";
import { Input } from "./input";
import { catalogModalities, type CatalogModality, type ModelCatalogEntry } from "./model-catalog-data";
import { ModelCatalogFilters, type ModelFacets } from "./model-catalog-filters";
import { Pagination } from "./pagination";
import { SkeletonBar } from "./states";
import { Tabs, TabsList, TabsTrigger } from "./tabs";

const emptyFacets: ModelFacets = { inputs: [], outputs: [], capabilities: [], context: "", series: "", basis: "", min: "", max: "" };
const listSize = 20;
export type ModalityTab = "all" | CatalogModality;
export type CatalogView = "list" | "table";
interface CatalogModel<T> { entry: ModelCatalogEntry; row: T }

function matchesFacets(entry: ModelCatalogEntry, facets: ModelFacets): boolean {
  if (facets.inputs.length && !facets.inputs.some((input) => entry.inputs.includes(input))) return false;
  if (facets.outputs.length && !facets.outputs.includes(entry.output)) return false;
  if (facets.capabilities.some((item) => !entry.capabilities.includes(item))) return false;
  if (facets.series && facets.series !== entry.series) return false;
  if (facets.context) {
    const context = entry.context === null ? "unknown" : entry.context < 32_000 ? "under32k" : entry.context < 128_000 ? "32k" : "128k";
    if (context !== facets.context) return false;
  }
  if (facets.basis) {
    if (entry.rate?.basis !== facets.basis) return false;
    const price = entry.rate.micro / 1_000_000;
    if (facets.min && price < Number(facets.min)) return false;
    if (facets.max && price > Number(facets.max)) return false;
  }
  return true;
}

function getSortValue<T>(row: T, column: ColumnDef<T>) {
  if (column.sortValue) return column.sortValue(row);
  const value = (row as Record<string, unknown>)[column.key];
  return typeof value === "string" || typeof value === "number" ? value : "";
}

export function ModelCatalog<T>({ models, columns, loading, currency, searchLabel, searchId, emptyMessage,
  selectedId, onSelect, extraFilters, externalFilterActive, onResetExternal, unitControl,
  renderCard, rowKey, isEligible, testIdPrefix, initialListId,
  modality, initialModality = "all", onModalityChange, view: controlledView, initialView = "list", onViewChange }: {
  models: CatalogModel<T>[];
  columns: ColumnDef<T>[];
  loading: boolean;
  currency: string;
  searchLabel: string;
  searchId?: string;
  emptyMessage: string;
  selectedId?: string;
  onSelect: (row: T) => void;
  extraFilters?: ReactNode;
  externalFilterActive?: boolean;
  onResetExternal?: () => void;
  unitControl: ReactNode;
  renderCard: (row: T, entry: ModelCatalogEntry) => ReactNode;
  rowKey: (row: T) => string;
  isEligible?: (row: T) => boolean;
  testIdPrefix: string;
  initialListId?: string;
  modality?: ModalityTab;
  initialModality?: ModalityTab;
  onModalityChange?: (modality: ModalityTab) => void;
  view?: CatalogView;
  initialView?: CatalogView;
  onViewChange?: (view: CatalogView) => void;
}) {
  const { locale, t } = useI18n();
  const tx = useSurfaceText();
  const [query, setQuery] = useState("");
  const [localTab, setLocalTab] = useState(initialModality);
  const [localView, setLocalView] = useState(initialView);
  const tab = modality ?? localTab;
  const view = controlledView ?? localView;
  const [sort, setSort] = useState<DataTableSort | null>(null);
  const [facets, setFacets] = useState(emptyFacets);
  const [page, setPage] = useState(1);
  const [filtersOpen, setFiltersOpen] = useState(false);
  const resultId = useId();
  const tabLabels: Record<ModalityTab, string> = {
    all: t("common.all"), LLM: t("catalog.text"), Image: t("modelScope.modalityImage"),
    Video: t("modelScope.modalityVideo"), Audio: t("modelScope.modalityAudio"),
    Embedding: t("modelScope.modalityEmbedding"), Rerank: t("modelScope.modalityRerank"),
  };
  const searchable = query.trim().toLocaleLowerCase();
  const eligible = models.filter(({ entry, row }) => (!isEligible || isEligible(row)) && matchesFacets(entry, facets) && (!searchable ||
    [entry.id, entry.name, entry.series, tabLabels[entry.modality], ...entry.searchTerms, ...entry.capabilities.map(tx)]
      .some((term) => term.toLocaleLowerCase().includes(searchable))));
  const counts = new Map<ModalityTab, number>([["all", eligible.length]]);
  for (const { entry } of eligible) counts.set(entry.modality, (counts.get(entry.modality) ?? 0) + 1);
  const matching = tab === "all" ? eligible : eligible.filter(({ entry }) => entry.modality === tab);
  const sortingColumn = sort && columns.find((column) => column.key === sort.key);
  const collator = useMemo(() => new Intl.Collator(locale, { numeric: true, sensitivity: "base" }), [locale]);
  const ordered = sortingColumn && sort ? [...matching].sort((left, right) => {
    const a = getSortValue(left.row, sortingColumn);
    const b = getSortValue(right.row, sortingColumn);
    const order = typeof a === "number" && typeof b === "number" ? a - b : collator.compare(String(a), String(b));
    return sort.dir === "asc" ? order : -order;
  }) : matching;
  const pageNumber = Math.min(page, Math.max(1, Math.ceil(ordered.length / listSize)));
  const active = Boolean(query || tab !== "all" || externalFilterActive || Object.values(facets).some((value) => value.length));
  const sortingOptions = columns.filter((column) => column.sortable);
  const listTestId = initialListId ?? `${testIdPrefix}-list`;

  function chooseModality(next: ModalityTab) {
    if (modality === undefined) setLocalTab(next);
    onModalityChange?.(next);
    setPage(1);
  }

  function chooseView(next: CatalogView) {
    if (controlledView === undefined) setLocalView(next);
    onViewChange?.(next);
  }

  function reset() {
    setQuery("");
    chooseModality("all");
    setFacets(emptyFacets);
    onResetExternal?.();
  }

  function updateSort(next: DataTableSort | null) {
    setSort(next);
    setPage(1);
  }

  const filters = (
    <ModelCatalogFilters entries={models.map(({ entry }) => entry)} value={facets} currency={currency}
      onChange={(next) => { setFacets(next); setPage(1); }} extra={extraFilters} active={active} onReset={reset} />
  );

  return (
    <div className="grid min-w-0 gap-4 lg:grid-cols-[240px_minmax(0,1fr)] lg:gap-6">
      <aside aria-label={t("catalog.filters")} className="hidden min-w-0 self-start lg:block">{filters}</aside>
      <div className="min-w-0 space-y-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <Button variant="outline" className="lg:hidden" data-testid={`${testIdPrefix}-filters`}
            aria-haspopup="dialog" onClick={(event) => {
              event.currentTarget.focus({ preventScroll: true });
              setFiltersOpen(true);
            }}>
            <SlidersHorizontal aria-hidden="true" className="size-4" />{t("catalog.filters")}
          </Button>
          <Input id={searchId} data-testid={searchId ?? `${testIdPrefix}-query`} aria-label={searchLabel} placeholder={searchLabel}
            value={query} onChange={(event) => { setQuery(event.target.value); setPage(1); }}
            leadingIcon={<Search className="size-4" />} containerClassName="min-w-28 flex-1" />
          <Select value={sort ? `${sort.dir}:${sort.key}` : ""} aria-label={t("catalog.sort")} data-testid={`${testIdPrefix}-sort`}
            onChange={(choice) => {
              const [dir, key] = choice.split(":");
              updateSort(key ? { key, dir: dir === "desc" ? "desc" : "asc" } : null);
            }}>
            <SelectOption value="">{t("catalog.defaultOrder")}</SelectOption>
            {sortingOptions.flatMap((column) => (["asc", "desc"] as const).map((direction) =>
              <SelectOption key={`${direction}:${column.key}`} value={`${direction}:${column.key}`}>
                {column.header} {direction === "asc" ? "↑" : "↓"}
              </SelectOption>))}
          </Select>
          {unitControl}
          <div role="group" aria-label={t("docs.viewMode")} className="flex gap-0.5 rounded-lg border border-border p-0.5">
            {([{ key: "list", text: t("catalog.list"), Icon: List, test: "cards" },
              { key: "table", text: t("catalog.table"), Icon: Table2, test: "table" }] as const)
              .map(({ key, text, Icon, test }) => (
                <Button key={key} size="sm" variant="ghost" aria-pressed={view === key} data-testid={`${testIdPrefix}-${test}`}
                  className={cn(view === key && "bg-selected text-fg")} onClick={() => chooseView(key)}>
                  <Icon className="size-3.5" aria-hidden="true" />{text}
                </Button>
              ))}
          </div>
        </div>

        <Tabs value={tab} onValueChange={(next) => chooseModality(next as ModalityTab)}>
          <TabsList aria-label={t("catalog.filterModality")}>
            {(["all", ...catalogModalities] as const).map((item) =>
              <TabsTrigger key={item} value={item} aria-controls={resultId} count={counts.get(item) ?? 0}>{tabLabels[item]}</TabsTrigger>)}
          </TabsList>
        </Tabs>

        <div id={resultId} role="tabpanel" aria-label={tabLabels[tab]} tabIndex={0}>
          {loading ? <div role="status" aria-label={t("common.loading")} className="grid gap-2">
            {[0, 1, 2].map((item) => <SkeletonBar key={item} className="h-20 rounded-xl" />)}
          </div> : view === "table" ? (
            <DataTable columns={columns} rows={ordered.map(({ row }) => row)} rowKey={rowKey}
              selectedKey={selectedId} onRowSelect={onSelect} sort={sort} onSortChange={updateSort}
              emptyMessage={emptyMessage} enableColumnToggle pageSizeOptions={[20, 50, 100]}
              onResetFilters={reset} hasActiveFilters={active} />
          ) : ordered.length ? (
            <>
              <div id={listTestId} data-testid={listTestId} className="grid min-w-0 gap-2.5">
                {ordered.slice((pageNumber - 1) * listSize, pageNumber * listSize).map(({ row, entry }) => (
                  <div className="min-w-0" key={entry.id}>{renderCard(row, entry)}</div>
                ))}
              </div>
              {ordered.length > listSize ? <Pagination page={pageNumber} pageSize={listSize} total={ordered.length} onPageChange={setPage} /> : null}
            </>
          ) : (
            <p role="status" className="rounded-xl border border-border bg-card px-4 py-8 text-center text-fg-2">{emptyMessage}</p>
          )}
        </div>
      </div>
      <Drawer open={filtersOpen} onOpenChange={setFiltersOpen} title={t("catalog.filters")}
        placement="left" mobilePlacement="left" width="min(280px, 85vw)">
        {filters}
      </Drawer>
    </div>
  );
}
