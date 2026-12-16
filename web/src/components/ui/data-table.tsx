import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

export interface ColumnDef<T> {
  key: string;
  header: string;
  align?: "left" | "right";
  mono?: boolean;
  className?: string;
  cell: (row: T) => ReactNode;
}

export function DataTable<T>({
  columns,
  rows,
  rowKey,
  selectedKey,
  onRowSelect,
  emptyMessage = "No records available.",
  className,
}: {
  columns: ColumnDef<T>[];
  rows: T[];
  rowKey: (row: T) => string;
  selectedKey?: string;
  onRowSelect?: (row: T) => void;
  emptyMessage?: string;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "w-full overflow-x-auto rounded-panel border border-hairline bg-panel",
        className,
      )}
    >
      <table className="w-full border-collapse text-left">
        <thead>
          <tr className="border-b border-hairline bg-panel">
            {columns.map((col) => (
              <th
                key={col.key}
                className={cn(
                  "sticky top-0 whitespace-nowrap px-3.5 py-2.5 text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary",
                  col.align === "right" ? "text-right" : "text-left",
                  col.className,
                )}
              >
                {col.header}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-hairline">
          {rows.length === 0 ? (
            <tr>
              <td
                colSpan={columns.length}
                className="px-4 py-8 text-center text-[13px] text-tertiary"
              >
                {emptyMessage}
              </td>
            </tr>
          ) : (
            rows.map((row) => {
              const id = rowKey(row);
              const active = selectedKey !== undefined && id === selectedKey;
              return (
                <tr
                  key={id}
                  onClick={onRowSelect ? () => onRowSelect(row) : undefined}
                  className={cn(
                    "min-h-9 transition-colors",
                    onRowSelect ? "cursor-pointer" : undefined,
                    active
                      ? "bg-elevated"
                      : "hover:bg-elevated",
                  )}
                >
                  {columns.map((col, idx) => (
                    <td
                      key={col.key}
                      className={cn(
                        "px-3.5 py-2.5 text-[13px] text-primary align-middle",
                        idx === 0 && active
                          ? "border-l-2 border-l-accent"
                          : undefined,
                        col.align === "right" ? "text-right" : "text-left",
                        col.mono ? "tabular-mono" : undefined,
                        col.className,
                      )}
                    >
                      {col.cell(row)}
                    </td>
                  ))}
                </tr>
              );
            })
          )}
        </tbody>
      </table>
    </div>
  );
}
