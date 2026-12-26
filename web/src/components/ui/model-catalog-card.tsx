import { ChevronRight } from "lucide-react";
import type { ReactNode } from "react";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { cn } from "@/lib/cn";
import { Badge } from "./badge";
import { ModelVendorIcon } from "./brand-icon";
import { Button } from "./button";
import { flowLabels, modelFlow, type ModelCatalogEntry } from "./model-catalog-data";

export function ModelFlowBadge({ entry }: { entry: ModelCatalogEntry }) {
  const { t } = useI18n();
  const expanded = `${entry.inputs.map((input) => t(flowLabels[input])).join(" + ")} → ${t(flowLabels[entry.output])}`;
  return (
    <Badge title={expanded} className="shrink-0 border border-border bg-surface text-fg-2 tabular-mono">
      <span className="sr-only">{expanded}</span>
      <span aria-hidden="true">{modelFlow(entry)}</span>
    </Badge>
  );
}

export function ModelCatalogCard({ entry, signals, price, actions, detailTestId, testId, selected, onDetails }: {
  entry: ModelCatalogEntry;
  signals?: ReactNode;
  price: ReactNode;
  actions?: ReactNode;
  testId?: string;
  detailTestId?: string;
  selected?: boolean;
  onDetails: () => void;
}) {
  const { locale, t } = useI18n();
  const tx = useSurfaceText();
  const subtitle = entry.description || entry.capabilities.map((key) => tx(key)).join(" · ");
  return (
    <article data-testid={testId} aria-current={selected || undefined}
      className={cn("min-w-0 space-y-2.5 rounded-xl border border-border bg-card p-3.5 transition-colors hover:border-border-strong sm:p-4", selected && "border-primary-border")}>
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <ModelVendorIcon modelId={entry.id} series={entry.series} displayName={entry.name} size="md" />
            <Badge tone="accent" className="max-w-28"><span className="truncate">{entry.series}</span></Badge>
            <h3 className="min-w-0 break-words text-base font-semibold">
              <button type="button" aria-haspopup="dialog" className="cursor-pointer rounded-sm text-left hover:text-primary"
                onClick={onDetails}>{entry.name}</button>
            </h3>
            <ModelFlowBadge entry={entry} />
          </div>
          {entry.name !== entry.id ? <p className="mt-1 break-all text-xs text-fg-2 tabular-mono">{entry.id}</p> : null}
        </div>
        {signals ? <div className="flex max-w-full flex-wrap items-center justify-end gap-1.5">{signals}</div> : null}
      </div>
      {subtitle ? <p className="line-clamp-2 break-words text-sm text-fg-2">{subtitle}</p> : null}
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2 border-t border-border pt-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2.5 text-xs tabular-nums">
          {entry.context !== null ? <span className="text-fg-2">{t("catalog.contextValue").replace("{count}", entry.context.toLocaleString(locale))}</span> : null}
          {price}
        </div>
        <div className="flex flex-wrap items-center gap-1">
          {actions}
          <Button size="sm" variant="ghost" data-testid={detailTestId} aria-haspopup="dialog"
            aria-label={`${t("docs.modelDetails")} ${entry.id}`} onClick={onDetails}>
            {t("docs.modelDetails")}<ChevronRight aria-hidden="true" className="size-3.5" />
          </Button>
        </div>
      </div>
    </article>
  );
}
