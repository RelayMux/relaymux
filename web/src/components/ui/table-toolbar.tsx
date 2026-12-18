import { Select as ArcoSelect } from "@arco-design/web-react";
import type { SelectProps as ArcoSelectProps } from "@arco-design/web-react";
import { RotateCcw } from "lucide-react";
import type { ComponentType, ReactNode } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { Button } from "./button";
import { TableColumnsMenu, type TableColumnToggleOption } from "./table-columns-menu";

type AriaSelectProps = ArcoSelectProps & { "aria-label"?: string };
const Select = ArcoSelect as unknown as ComponentType<AriaSelectProps>;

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
    <div className={cn("flex flex-wrap items-center justify-between gap-2 px-4 py-2.5", className)}>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        {toolbarRight}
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

      {showPageSize || toggleColumns.length > 0 ? (
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {showPageSize ? (
            <div className="inline-flex items-center gap-1.5 text-[12px] text-arco-text-3">
              <span>{text.rowsPerPage}</span>
              <Select
                aria-label={text.rowsPerPage}
                size="small"
                value={currentSize}
                options={options.map((option) => ({ label: String(option), value: option }))}
                onChange={(value) => onPageSizeChange?.(Number(value))}
                style={{ width: 72 }}
                data-testid="table-page-size"
              />
            </div>
          ) : null}
          {toggleColumns.length > 0 ? (
            <TableColumnsMenu
              columns={columns ?? []}
              onToggleColumn={onToggleColumn}
              label={text.columns}
              lockedLabel={t("table.keepOneColumn")}
            />
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
