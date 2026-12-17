import { ChevronDown, ChevronsUpDown, ChevronUp } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { Pagination } from "./pagination";
import { TableToolbar, type TableToolbarLabels } from "./table-toolbar";

export interface ColumnDef<T> {
  key: string;
  header: string;
  align?: "left" | "right";
  mono?: boolean;
  className?: string;
  cell: (row: T) => ReactNode;
  sortable?: boolean;
  sortValue?: (row: T) => string | number;
  hideable?: boolean;
  defaultHidden?: boolean;
}

export interface DataTableSort {
  key: string;
  dir: "asc" | "desc";
}

function compareSortValues(left: string | number, right: string | number): number {
  if (typeof left === "number" && typeof right === "number") return left - right;
  return String(left).localeCompare(String(right), undefined, { numeric: true, sensitivity: "base" });
}

export function DataTable<T>({
  columns,
  rows,
  rowKey,
  selectedKey,
  onRowSelect,
  emptyMessage,
  className,
  enableColumnToggle = false,
  pageSize,
  pageSizeOptions,
  onPageSizeChange,
  onResetFilters,
  hasActiveFilters = false,
  framed = true,
  toolbarRight,
  labels,
  sort,
  onSortChange,
}: {
  columns: ColumnDef<T>[];
  rows: T[];
  rowKey: (row: T) => string;
  selectedKey?: string;
  onRowSelect?: (row: T) => void;
  emptyMessage?: string;
  className?: string;
  enableColumnToggle?: boolean;
  pageSize?: number;
  pageSizeOptions?: number[];
  onPageSizeChange?: (size: number) => void;
  onResetFilters?: () => void;
  hasActiveFilters?: boolean;
  framed?: boolean;
  toolbarRight?: ReactNode;
  labels?: TableToolbarLabels;
  sort?: DataTableSort | null;
  onSortChange?: (sort: DataTableSort | null) => void;
}) {
  const { t } = useI18n();
  const options = pageSizeOptions && pageSizeOptions.length > 0 ? pageSizeOptions : [20, 50, 100];
  const initialPageSize =
    pageSize !== undefined && options.includes(pageSize)
      ? pageSize
      : options.includes(20)
        ? 20
        : options[0] ?? 20;
  const [visibilityOverride, setVisibilityOverride] = useState<Record<string, boolean>>({});
  const [internalSort, setInternalSort] = useState<DataTableSort | null>(null);
  const [localPageSize, setLocalPageSize] = useState(initialPageSize);
  const [page, setPage] = useState(1);

  const isServerPaged = pageSize !== undefined && onPageSizeChange !== undefined;
  const localPagination =
    !isServerPaged && Boolean(enableColumnToggle || (pageSizeOptions && pageSizeOptions.length > 0));
  const showPageSize = localPagination || isServerPaged;
  const showToolbar = Boolean(enableColumnToggle || showPageSize || onResetFilters || toolbarRight);
  const controlledSort = sort !== undefined;
  const activeSort = controlledSort ? sort : internalSort;
  const effectivePageSize = Math.max(
    1,
    localPagination ? localPageSize : pageSize ?? localPageSize,
  );
  const isColumnVisible = (column: ColumnDef<T>) =>
    visibilityOverride[column.key] ?? !column.defaultHidden;
  const visibleColumns = columns.filter(isColumnVisible);
  const rowCount = rows.length;
  const firstRowKey = rowCount > 0 ? rowKey(rows[0]) : "";
  const lastRowKey = rowCount > 1 ? rowKey(rows[rowCount - 1]) : "";
  const sortKey = activeSort?.key ?? "";
  const sortDir = activeSort?.dir ?? "";

  useEffect(() => {
    setPage(1);
  }, [rowCount, firstRowKey, lastRowKey, effectivePageSize, sortKey, sortDir, localPagination]);

  function toggleColumn(key: string) {
    const column = columns.find((item) => item.key === key);
    if (!column) return;
    const visibleCount = columns.filter(isColumnVisible).length;
    if (isColumnVisible(column) && visibleCount <= 1) return;
    setVisibilityOverride((prev) => ({ ...prev, [key]: !isColumnVisible(column) }));
  }

  function handleSort(column: ColumnDef<T>) {
    if (!column.sortable) return;
    const current = activeSort;
    const nextDir: "asc" | "desc" | null =
      current?.key === column.key ? (current.dir === "asc" ? "desc" : null) : "asc";
    const next: DataTableSort | null = nextDir ? { key: column.key, dir: nextDir } : null;
    if (!controlledSort) setInternalSort(next);
    onSortChange?.(next);
  }

  function handlePageSizeChange(size: number) {
    if (isServerPaged) {
      onPageSizeChange?.(size);
      return;
    }
    if (!localPagination) return;
    setLocalPageSize(size);
    setPage(1);
    onPageSizeChange?.(size);
  }

  function handleResetFilters() {
    setPage(1);
    onResetFilters?.();
  }

  function sortedRows(): T[] {
    if (controlledSort || !internalSort) return rows;
    const column = columns.find((item) => item.key === internalSort.key);
    if (!column) return rows;
    const factor = internalSort.dir === "asc" ? 1 : -1;
    const valueFor = (row: T): string | number => {
      if (column.sortValue) return column.sortValue(row);
      const raw = (row as unknown as Record<string, unknown>)[column.key];
      return typeof raw === "number" || typeof raw === "string" ? raw : "";
    };
    return [...rows].sort((left, right) => compareSortValues(valueFor(left), valueFor(right)) * factor);
  }

  const sorted = sortedRows();
  const pageCount = Math.max(1, Math.ceil(sorted.length / effectivePageSize));
  const currentPage = Math.min(Math.max(1, page), pageCount);
  const pageRows = localPagination
    ? sorted.slice((currentPage - 1) * effectivePageSize, currentPage * effectivePageSize)
    : sorted;
  const emptyText = emptyMessage ?? t("table.empty");
  const columnOptions = columns.map((column) => ({
    key: column.key,
    label: column.header || column.key,
    visible: isColumnVisible(column),
    hideable: column.hideable !== false,
  }));

  return (
    <div
      className={cn(
        "w-full overflow-hidden rounded-panel",
        framed ? "border border-hairline bg-panel shadow-panel" : undefined,
        className,
      )}
    >
      {showToolbar ? (
        <TableToolbar
          className="border-b border-hairline"
          columns={enableColumnToggle ? columnOptions : undefined}
          onToggleColumn={enableColumnToggle ? toggleColumn : undefined}
          pageSize={localPagination ? localPageSize : pageSize ?? localPageSize}
          pageSizeOptions={pageSizeOptions}
          onPageSizeChange={showPageSize ? handlePageSizeChange : undefined}
          showPageSize={showPageSize}
          onResetFilters={onResetFilters ? handleResetFilters : undefined}
          hasActiveFilters={hasActiveFilters}
          toolbarRight={toolbarRight}
          labels={labels}
        />
      ) : null}
      <div className="w-full overflow-x-auto">
        <table className="w-full border-collapse text-left">
          <thead>
            <tr className="border-b border-hairline bg-panel">
              {visibleColumns.map((column) => {
                const activeDir = activeSort?.key === column.key ? activeSort.dir : null;
                return (
                  <th
                    key={column.key}
                    aria-sort={
                      column.sortable
                        ? activeDir === "asc"
                          ? "ascending"
                          : activeDir === "desc"
                            ? "descending"
                            : "none"
                        : undefined
                    }
                    className={cn(
                      "sticky top-0 whitespace-nowrap bg-panel px-3.5 py-2.5 text-[12px] font-medium uppercase tracking-[0.06em] text-tertiary",
                      column.align === "right" ? "text-right" : "text-left",
                      column.className,
                    )}
                  >
                    {column.sortable ? (
                      <button
                        type="button"
                        onClick={() => handleSort(column)}
                        title={
                          activeDir === "asc"
                            ? labels?.sortAscending ?? t("table.sortAscending")
                            : activeDir === "desc"
                              ? labels?.sortDescending ?? t("table.sortDescending")
                              : labels?.sortBy ?? t("table.sortBy")
                        }
                        className={cn(
                          "inline-flex items-center gap-1 rounded-control font-medium uppercase tracking-[0.06em] text-tertiary transition-colors hover:text-primary focus-visible:text-primary focus-visible:outline-none cursor-pointer",
                          column.align === "right" ? "flex-row-reverse" : undefined,
                        )}
                      >
                        <span>{column.header}</span>
                        {activeDir === "asc" ? (
                          <ChevronUp className="h-3.5 w-3.5 text-accent" />
                        ) : activeDir === "desc" ? (
                          <ChevronDown className="h-3.5 w-3.5 text-accent" />
                        ) : (
                          <ChevronsUpDown className="h-3.5 w-3.5 opacity-50" />
                        )}
                      </button>
                    ) : (
                      column.header
                    )}
                  </th>
                );
              })}
            </tr>
          </thead>
          <tbody className="divide-y divide-hairline">
            {pageRows.length === 0 ? (
              <tr>
                <td
                  colSpan={Math.max(1, visibleColumns.length)}
                  className="px-4 py-8 text-center text-[14px] text-tertiary"
                >
                  {emptyText}
                </td>
              </tr>
            ) : (
              pageRows.map((row) => {
                const id = rowKey(row);
                const active = selectedKey !== undefined && id === selectedKey;
                return (
                  <tr
                    key={id}
                    onClick={onRowSelect ? () => onRowSelect(row) : undefined}
                    className={cn(
                      "h-12 transition-colors",
                      onRowSelect ? "cursor-pointer" : undefined,
                      active ? "bg-elevated" : "hover:bg-elevated",
                    )}
                  >
                    {visibleColumns.map((column, idx) => (
                      <td
                        key={column.key}
                        className={cn(
                          "px-3.5 py-3 text-[14px] text-primary align-middle",
                          idx === 0 && active ? "border-l-2 border-l-accent" : undefined,
                          column.align === "right" ? "text-right" : "text-left",
                          column.mono ? "tabular-mono" : undefined,
                          column.className,
                        )}
                      >
                        {column.cell(row)}
                      </td>
                    ))}
                  </tr>
                );
              })
            )}
          </tbody>
        </table>
      </div>
      {localPagination ? (
        <Pagination
          page={currentPage}
          pageSize={effectivePageSize}
          total={sorted.length}
          onPageChange={setPage}
        />
      ) : null}
    </div>
  );
}
