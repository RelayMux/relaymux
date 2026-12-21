import {
  flexRender, getCoreRowModel, getPaginationRowModel, getSortedRowModel, useReactTable,
  type Column, type ColumnDef as TanStackColumnDef, type SortingState, type VisibilityState,
} from "@tanstack/react-table";
import { ArrowDown, ArrowDownUp, ArrowUp } from "lucide-react";
import { useEffect, useMemo, useState, type CSSProperties, type ReactNode } from "react";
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
  /** Sticky column edge, used for fixed columns (pair with width). */
  fixed?: "left" | "right";
  width?: number | string;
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
  maxHeight,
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
  /** Optional body max height; when set the header stays visible during vertical scroll. */
  maxHeight?: number | string;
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
  const hasToolbarControls = Boolean(enableColumnToggle || showPageSize || onResetFilters || toolbarRight);
  const showToolbar =
    hasToolbarControls && (rows.length > 0 || hasActiveFilters || Boolean(toolbarRight));
  const controlledSort = sort !== undefined;
  const activeSort = controlledSort ? sort : internalSort;
  const effectivePageSize = Math.max(
    1,
    localPagination ? localPageSize : pageSize ?? localPageSize,
  );
  const visibility = useMemo<VisibilityState>(() => Object.fromEntries(
    columns.map((column) => [column.key, visibilityOverride[column.key] ?? !column.defaultHidden]),
  ), [columns, visibilityOverride]);
  const definitions = useMemo<TanStackColumnDef<T>[]>(() => columns.map((column) => ({
    id: column.key,
    header: column.header,
    accessorFn: (row) => {
      if (column.sortValue) return column.sortValue(row);
      const raw = (row as Record<string, unknown>)[column.key];
      return typeof raw === "number" || typeof raw === "string" ? raw : "";
    },
    sortingFn: (left, right, id) => compareSortValues(left.getValue(id), right.getValue(id)),
    enableSorting: Boolean(column.sortable),
    sortDescFirst: false,
    cell: ({ row }) => column.cell(row.original),
  })), [columns]);
  const pinning = useMemo(() => ({
    left: columns.filter((column) => column.fixed === "left").map((column) => column.key),
    right: columns.filter((column) => column.fixed === "right").map((column) => column.key),
  }), [columns]);
  const columnById = new Map(columns.map((column) => [column.key, column]));
  const sortKey = activeSort?.key;
  const sortDir = activeSort?.dir;
  const sorting: SortingState = sortKey ? [{ id: sortKey, desc: sortDir === "desc" }] : [];
  const rowCount = rows.length;
  const firstRowKey = rowCount ? rowKey(rows[0]) : "";
  const lastRowKey = rowCount > 1 ? rowKey(rows[rowCount - 1]) : "";
  const pages = Math.max(1, Math.ceil(rowCount / effectivePageSize));
  const currentPage = Math.min(page, pages);

  useEffect(() => {
    setPage(1);
  }, [rowCount, firstRowKey, lastRowKey, effectivePageSize, sortKey, sortDir, localPagination]);

  const table = useReactTable({
    data: rows,
    columns: definitions,
    state: {
      sorting,
      columnVisibility: visibility,
      columnPinning: pinning,
      pagination: { pageIndex: currentPage - 1, pageSize: effectivePageSize },
    },
    getRowId: rowKey,
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    manualSorting: controlledSort,
    manualPagination: !localPagination,
    autoResetPageIndex: false,
    enableMultiSort: false,
    onSortingChange: (updater) => {
      const first = (typeof updater === "function" ? updater(sorting) : updater)[0];
      const next: DataTableSort | null = first ? { key: first.id, dir: first.desc ? "desc" : "asc" } : null;
      if (!controlledSort) setInternalSort(next);
      onSortChange?.(next);
    },
    onColumnVisibilityChange: (updater) => {
      const next = typeof updater === "function" ? updater(visibility) : updater;
      setVisibilityOverride((current) => {
        const updated = { ...current };
        for (const column of columns) {
          if (next[column.key] !== visibility[column.key]) updated[column.key] = next[column.key];
        }
        return updated;
      });
    },
  });
  const displayedRows = table.getRowModel().rows;
  const visibleColumns = table.getVisibleLeafColumns();
  const columnOptions = columns.map((column) => ({
    key: column.key,
    label: column.header || column.key,
    visible: visibility[column.key],
    hideable: column.hideable !== false,
  }));

  function cellStyle(column: Column<T>): CSSProperties {
    const def = columnById.get(column.id);
    const width = def?.width;
    const pinned = column.getIsPinned();
    if (!pinned) return { width };
    const peers = pinned === "left" ? table.getLeftVisibleLeafColumns() : table.getRightVisibleLeafColumns();
    const index = peers.indexOf(column);
    const preceding = pinned === "left" ? peers.slice(0, index) : peers.slice(index + 1);
    const stickyWidth = (id: string) => columnById.get(id)?.width ?? 150;
    const offsets = preceding.map(({ id }) => {
      const value = stickyWidth(id);
      return typeof value === "number" ? `${value}px` : value;
    });
    const pinnedWidth = stickyWidth(column.id);
    return {
      position: "sticky",
      [pinned]: offsets.length ? `calc(${offsets.join(" + ")})` : 0,
      width: pinnedWidth,
      minWidth: pinnedWidth,
      maxWidth: pinnedWidth,
    };
  }

  function toggleColumn(id: string) {
    const column = table.getColumn(id);
    if (!column || columnById.get(id)?.hideable === false) return;
    if (column.getIsVisible() && visibleColumns.length <= 1) return;
    column.toggleVisibility();
  }

  return (
    <div className={cn("w-full min-w-0 max-w-full", framed && "overflow-hidden rounded-xl border border-border bg-card", className)}>
      {showToolbar ? (
        <TableToolbar
          columns={enableColumnToggle ? columnOptions : undefined}
          onToggleColumn={enableColumnToggle ? toggleColumn : undefined}
          pageSize={effectivePageSize}
          pageSizeOptions={pageSizeOptions}
          onPageSizeChange={showPageSize ? (size) => {
            if (!isServerPaged) {
              setLocalPageSize(size);
              setPage(1);
            }
            onPageSizeChange?.(size);
          } : undefined}
          showPageSize={showPageSize}
          onResetFilters={onResetFilters ? () => { setPage(1); onResetFilters(); } : undefined}
          hasActiveFilters={hasActiveFilters}
          toolbarRight={toolbarRight}
          labels={labels}
        />
      ) : null}
      <div className="min-w-0 max-w-full overflow-auto" style={{ maxHeight }}>
        <table className="w-full min-w-max border-separate border-spacing-0 text-sm">
          <thead className={cn("bg-surface text-fg-2", maxHeight !== undefined && "sticky top-0 z-20")}>
            {table.getHeaderGroups().map((group) => (
              <tr key={group.id}>
                {group.headers.map((header) => {
                  const column = header.column;
                  const direction = column.getIsSorted();
                  const sortable = column.getCanSort();
                  const Icon = direction === "asc" ? ArrowUp : direction === "desc" ? ArrowDown : ArrowDownUp;
                  const def = columnById.get(column.id);
                  return (
                    <th key={header.id} scope="col" style={cellStyle(column)}
                      aria-sort={sortable ? direction === "asc" ? "ascending" : direction === "desc" ? "descending" : "none" : undefined}
                      className={cn("border-b border-border bg-surface px-4 py-2.5 font-semibold",
                        column.getIsPinned() && "z-10", def?.align === "right" ? "text-right" : "text-left", def?.className)}>
                      {sortable ? (
                        <button type="button" onClick={column.getToggleSortingHandler()}
                          className="inline-flex cursor-pointer items-center gap-1.5 rounded-sm text-inherit">
                          {flexRender(column.columnDef.header, header.getContext())}
                          <Icon aria-hidden="true" className={cn("size-3.5", direction && "text-primary")} />
                        </button>
                      ) : flexRender(column.columnDef.header, header.getContext())}
                    </th>
                  );
                })}
              </tr>
            ))}
          </thead>
          <tbody>
            {displayedRows.length ? displayedRows.map((row) => (
              <tr key={row.id} data-selected={selectedKey === row.id || undefined}
                className={cn("group hover:bg-hover data-selected:bg-selected", onRowSelect && "cursor-pointer")}
                tabIndex={onRowSelect ? 0 : undefined}
                onClick={onRowSelect ? () => onRowSelect(row.original) : undefined}
                onKeyDown={onRowSelect ? (event) => {
                  if (event.target === event.currentTarget && (event.key === "Enter" || event.key === " ")) {
                    event.preventDefault();
                    onRowSelect(row.original);
                  }
                } : undefined}>
                {row.getVisibleCells().map((cell) => {
                  const def = columnById.get(cell.column.id);
                  const pinned = cell.column.getIsPinned();
                  return (
                    <td key={cell.id} style={cellStyle(cell.column)}
                      className={cn("border-b border-border px-4 py-2.5 align-middle",
                        def?.align === "right" ? "text-right" : "text-left",
                        pinned && "z-10 bg-card group-hover:bg-surface group-data-selected:bg-surface-2",
                        def?.className)}>
                      {def?.mono ? <div className="tabular-mono">{flexRender(cell.column.columnDef.cell, cell.getContext())}</div>
                        : flexRender(cell.column.columnDef.cell, cell.getContext())}
                    </td>
                  );
                })}
              </tr>
            )) : (
              <tr><td colSpan={Math.max(1, visibleColumns.length)} className="px-4 py-8 text-center text-fg-2">
                {emptyMessage ?? t("table.empty")}
              </td></tr>
            )}
          </tbody>
        </table>
      </div>
      {localPagination ? <Pagination page={currentPage} pageSize={effectivePageSize} total={rowCount} onPageChange={setPage} /> : null}
    </div>
  );
}
