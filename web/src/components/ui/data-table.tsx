import { Card, Table } from "@arco-design/web-react";
import type { TableColumnProps, TableProps } from "@arco-design/web-react";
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
  /** Sticky column edge, mapped to Arco Table fixed columns (pair with width). */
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
  /** Optional body max height; when set Arco renders a fixed/sticky header. */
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

  const tableColumns: TableColumnProps<T>[] = visibleColumns.map((column) => {
    const activeDir = activeSort?.key === column.key ? activeSort.dir : null;
    const sortable = Boolean(column.sortable);
    const ariaSort = activeDir === "asc" ? "ascending" : activeDir === "desc" ? "descending" : "none";
    return {
      key: column.key,
      title: sortable ? (
        <button
          type="button"
          className="cursor-pointer border-0 bg-transparent p-0 text-inherit [font:inherit]"
        >
          {column.header}
        </button>
      ) : (
        column.header
      ),
      align: column.align,
      className: column.className,
      width: column.width,
      fixed: column.fixed,
      sorter: sortable ? true : undefined,
      sortOrder: sortable && activeDir ? (activeDir === "asc" ? "ascend" : "descend") : undefined,
      onHeaderCell: sortable ? () => ({ "aria-sort": ariaSort }) : undefined,
      render: (_value: unknown, record: T) => {
        const content = column.cell(record);
        return column.mono ? <div className="tabular-mono">{content}</div> : content;
      },
    };
  });

  const handleTableChange: NonNullable<TableProps<T>["onChange"]> = (
    _pagination,
    sorter,
    _filters,
    extra,
  ) => {
    if (extra.action !== "sort") return;
    const info = Array.isArray(sorter) ? sorter[0] : sorter;
    const field = info?.field;
    if (field === undefined || field === null) return;
    const column = columns.find((item) => item.key === String(field));
    if (column?.sortable) handleSort(column);
  };

  function tableRowClassName(record: T) {
    const selected = selectedKey !== undefined && rowKey(record) === selectedKey;
    return cn(
      onRowSelect ? "cursor-pointer" : undefined,
      selected ? "arco-table-tr-hover" : undefined,
    );
  }

  const content = (
    <>
      {showToolbar ? (
        <TableToolbar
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
      <div className="w-full min-w-0 max-w-full">
        <Table<T>
          className="w-full"
          columns={tableColumns}
          data={pageRows}
          rowKey={rowKey}
          size="default"
          border={false}
          hover
          pagination={false}
          scroll={pageRows.length > 0 ? { x: "max-content", y: maxHeight } : undefined}
          onChange={handleTableChange}
          onRow={
            onRowSelect
              ? (record: T) => ({
                  onClick: () => onRowSelect(record),
                })
              : undefined
          }
          rowClassName={tableRowClassName}
          noDataElement={<span className="text-arco-text-3">{emptyText}</span>}
        />
      </div>
      {localPagination ? (
        <Pagination
          page={currentPage}
          pageSize={effectivePageSize}
          total={sorted.length}
          onPageChange={setPage}
        />
      ) : null}
    </>
  );

  if (framed) {
    return (
      <Card
        bordered
        className={cn(
          "w-full min-w-0 max-w-full overflow-hidden rounded-arco-large border-arco-border-1",
          className,
        )}
        bodyStyle={{ padding: 0 }}
      >
        {content}
      </Card>
    );
  }

  return <div className={cn("w-full min-w-0 max-w-full", className)}>{content}</div>;
}
