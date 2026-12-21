import { Button } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { PriceUnit } from "./m6-types";

export function DocsPriceUnit({ unit, onChange }: { unit: PriceUnit; onChange: (unit: PriceUnit) => void }) {
  const { t } = useI18n();
  return (
    <div role="group" aria-label={t("docs.priceUnit")} className="flex gap-0.5 rounded-lg border border-border p-0.5">
      {(["1m", "1k"] as const).map((value) => (
        <Button key={value} variant={unit === value ? "secondary" : "ghost"} size="sm"
          aria-pressed={unit === value} data-testid={`docs-unit-${value}`}
          onClick={() => onChange(value)} className="tabular-mono">/{value.toUpperCase()}</Button>
      ))}
    </div>
  );
}
