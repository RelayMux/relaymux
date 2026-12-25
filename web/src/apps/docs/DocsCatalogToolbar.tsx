import { PriceUnitToggle } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { PriceUnit } from "./m6-types";

export function DocsPriceUnit({ unit, onChange }: { unit: PriceUnit; onChange: (unit: PriceUnit) => void }) {
  const { t } = useI18n();
  return <PriceUnitToggle unit={unit} onChange={onChange} label={t("docs.priceUnit")} testId="docs-unit" />;
}
