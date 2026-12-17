import { ChevronLeft, ChevronRight } from "lucide-react";
import { Button } from "./button";

export function Pagination({
  page,
  pageSize,
  total,
  onPageChange,
  summaryLabel,
}: {
  page: number;
  pageSize: number;
  total: number;
  onPageChange: (page: number) => void;
  summaryLabel?: string;
}) {
  const safePageSize = Math.max(1, pageSize);
  const totalPages = Math.max(1, Math.ceil(total / safePageSize));
  const current = Math.min(Math.max(1, page), totalPages);
  const start = total === 0 ? 0 : (current - 1) * safePageSize + 1;
  const end = Math.min(total, current * safePageSize);
  const label = summaryLabel ?? `${start}-${end} / ${total}`;

  return (
    <div className="flex flex-wrap items-center justify-between gap-2 border-t border-hairline px-3 py-2 text-[12px] text-secondary">
      <span className="tabular-mono">{label}</span>
      <div className="flex items-center gap-1.5">
        <span className="tabular-mono text-tertiary">
          {current} / {totalPages}
        </span>
        <Button
          size="sm"
          variant="secondary"
          disabled={current <= 1}
          onClick={() => onPageChange(current - 1)}
          aria-label="Previous page"
          data-testid="pagination-prev"
        >
          <ChevronLeft className="h-3.5 w-3.5" />
        </Button>
        <Button
          size="sm"
          variant="secondary"
          disabled={current >= totalPages}
          onClick={() => onPageChange(current + 1)}
          aria-label="Next page"
          data-testid="pagination-next"
        >
          <ChevronRight className="h-3.5 w-3.5" />
        </Button>
      </div>
    </div>
  );
}
