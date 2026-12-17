import { RotateCcw } from "lucide-react";
import type { ReactNode } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { Button } from "./button";
import { TableColumnsMenu, type TableColumnToggleOption } from "./table-columns-menu";

export interface TableToolbarLabels {
  columns?: string;
  rowsPerPage?: string;
  resetFilters?: string;
  sortBy?: string;
  sortAscending?: string;
  sortDescending?: string;
}

export interface TableToolbarProps {
  columns?: TableColumnToggleOption[];
  onToggleColumn?: (key: string) => void;
  pageSize?: number;
  pageSizeOptions?: number[];
  onPageSizeChange?: (size: number) => void;
  onResetFilters?: () => void;
  hasActiveFilters?: boolean;
  toolbarRight?: ReactNode;
  labels?: TableToolbarLabels;
  showPageSize?: boolean;
  className?: string;
}

export function TableToolbar({
  columns,
  onToggleColumn,
  pageSize,
  pageSizeOptions,
  onPageSizeChange,
  onResetFilters,
  hasActiveFilters = false,
  toolbarRight,
  labels,
  showPageSize = true,
  className,
}: TableToolbarProps) {
  const { t } = useI18n();
  const text = {
    columns: labels?.columns ?? t("table.columns"),
    rowsPerPage: labels?.rowsPerPage ?? t("table.rowsPerPage"),
    resetFilters: labels?.resetFilters ?? t("table.resetFilters"),
  };
  const toggleColumns = (columns ?? []).filter((column) => column.hideable !== false);
  const options = pageSizeOptions && pageSizeOptions.length > 0 ? pageSizeOptions : [20, 50, 100];
  const currentSize =
    pageSize !== undefined && options.includes(pageSize)
      ? pageSize
      : options.includes(20)
        ? 20
        : options[0];

  return (
    <div className={cn("flex flex-wrap items-center justify-between gap-2 px-4 py-3", className)}>
      <div className="flex flex-wrap items-center gap-2">
        {toggleColumns.length > 0 ? (
          <TableColumnsMenu
            columns={toggleColumns}
            onToggleColumn={onToggleColumn}
            label={text.columns}
            lockedLabel={t("table.keepOneColumn")}
          />
        ) : null}
        {onResetFilters ? (
          <Button
            size="sm"
            variant="ghost"
            disabled={!hasActiveFilters}
            onClick={onResetFilters}
            data-testid="table-reset-filters"
          >
            <RotateCcw className="h-3.5 w-3.5" />
            <span>{text.resetFilters}</span>
          </Button>
        ) : null}
      </div>

      {showPageSize || toolbarRight ? (
        <div className="flex flex-wrap items-center gap-2">
          {showPageSize ? (
            <label className="inline-flex items-center gap-1.5 text-[12px] text-secondary">
              <span>{text.rowsPerPage}</span>
              <select
                value={currentSize}
                onChange={(event) => onPageSizeChange?.(Number(event.target.value))}
                aria-label={text.rowsPerPage}
                data-testid="table-page-size"
                className="h-9 rounded-control border border-hairline bg-panel px-2 text-[12px] text-primary transition-colors focus:border-accent focus:outline-none"
              >
                {options.map((option) => (
                  <option key={option} value={option}>
                    {option}
                  </option>
                ))}
              </select>
            </label>
          ) : null}
          {toolbarRight}
        </div>
      ) : null}
    </div>
  );
}
