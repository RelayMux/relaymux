import { ArrowLeftRight } from "lucide-react";
import { Button } from "./button";
import type { PriceUnit } from "@/lib/catalog-pricing";

export function PriceUnitToggle({ unit, onChange, label, testId, cycle = false }: {
  unit: PriceUnit;
  onChange: (unit: PriceUnit) => void;
  label: string;
  testId: string;
  cycle?: boolean;
}) {
  if (cycle) {
    return (
      <Button variant="outline" data-testid={testId} aria-label={label} onClick={() => onChange(unit === "1m" ? "1k" : "1m")}>
        <ArrowLeftRight aria-hidden="true" className="size-3.5" />
        <span className="tabular-mono">/{unit.toUpperCase()}</span>
      </Button>
    );
  }
  return (
    <div role="group" aria-label={label} className="flex gap-0.5 rounded-lg border border-border p-0.5">
      {(["1m", "1k"] as const).map((value) => (
        <Button key={value} variant={unit === value ? "secondary" : "ghost"} size="sm"
          aria-pressed={unit === value} data-testid={`${testId}-${value}`}
          onClick={() => onChange(value)} className="tabular-mono">/{value.toUpperCase()}</Button>
      ))}
    </div>
  );
}
