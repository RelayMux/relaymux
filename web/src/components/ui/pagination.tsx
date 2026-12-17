import { Pagination as ArcoPagination } from "@arco-design/web-react";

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
  const safeTotal = Math.max(0, total);
  if (safeTotal === 0) return null;
  const totalPages = Math.ceil(safeTotal / safePageSize);
  const current = Math.min(Math.max(1, page), totalPages);
  const start = (current - 1) * safePageSize + 1;
  const end = Math.min(safeTotal, current * safePageSize);
  const label = summaryLabel ?? `${start}-${end} / ${safeTotal}`;

  return (
    <ArcoPagination
      current={current}
      pageSize={safePageSize}
      total={safeTotal}
      showTotal={() => <span className="tabular-mono">{label}</span>}
      onChange={(pageNumber) => onPageChange(pageNumber)}
      className="w-full min-w-0 flex-wrap justify-between gap-2 px-4 py-3"
    />
  );
}
