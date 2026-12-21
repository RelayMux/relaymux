import { ChevronLeft, ChevronRight } from "lucide-react";
import { useI18n } from "@/i18n";
import { Button } from "./button";

export function Pagination({ page, pageSize, total, onPageChange, summaryLabel }: {
  page: number; pageSize: number; total: number;
  onPageChange: (page: number) => void; summaryLabel?: string;
}) {
  const { t } = useI18n();
  const size = Math.max(1, pageSize);
  if (total <= 0) return null;
  const pages = Math.ceil(total / size);
  const current = Math.min(Math.max(1, page), pages);
  const start = (current - 1) * size + 1;
  const end = Math.min(total, current * size);
  const pageNumbers = Array.from(new Set([1, current - 1, current, current + 1, pages]))
    .filter((number) => number >= 1 && number <= pages).sort((a, b) => a - b);
  return (
    <nav className="flex min-w-0 flex-wrap items-center justify-between gap-2 border-t border-border px-4 py-3">
      <span className="text-xs text-fg-2 tabular-mono">{summaryLabel ?? `${start}-${end} / ${total}`}</span>
      <div className="flex flex-wrap items-center gap-1">
        <Button size="icon" variant="ghost" aria-label={t("common.previousPage")}
          disabled={current === 1} onClick={() => onPageChange(current - 1)}>
          <ChevronLeft aria-hidden="true" className="size-4" />
        </Button>
        {pageNumbers.map((number, index) => (
          <span key={number} className="inline-flex items-center gap-1">
            {index && number - pageNumbers[index - 1] > 1 ? <span aria-hidden="true">…</span> : null}
            <Button size="sm" variant={number === current ? "secondary" : "ghost"}
              aria-current={number === current ? "page" : undefined} onClick={() => onPageChange(number)}>
              {number}
            </Button>
          </span>
        ))}
        <Button size="icon" variant="ghost" aria-label={t("common.nextPage")}
          disabled={current === pages} onClick={() => onPageChange(current + 1)}>
          <ChevronRight aria-hidden="true" className="size-4" />
        </Button>
      </div>
    </nav>
  );
}
