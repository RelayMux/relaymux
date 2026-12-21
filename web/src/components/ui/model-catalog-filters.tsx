import type { ReactNode } from "react";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import type { SurfaceKey } from "@/i18n/en-surface";
import { Accordion, type AccordionItem } from "./accordion";
import { Button } from "./button";
import { Checkbox, Select, SelectOption } from "./form-controls";
import { Input } from "./input";
import { flowLabels, type FlowKind, type ModelCatalogEntry, type PriceBasis } from "./model-catalog-data";

type ContextFilter = "unknown" | "under32k" | "32k" | "128k";
export interface ModelFacets {
  inputs: FlowKind[];
  outputs: FlowKind[];
  capabilities: SurfaceKey[];
  context: ContextFilter | "";
  series: string;
  basis: PriceBasis | "";
  min: string;
  max: string;
}

export function ModelCatalogFilters({ entries, value, onChange, extra, currency, active, onReset }: {
  entries: ModelCatalogEntry[];
  value: ModelFacets;
  onChange: (facets: ModelFacets) => void;
  extra?: ReactNode;
  currency: string;
  active: boolean;
  onReset: () => void;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const inputs = [...new Set(entries.flatMap((entry) => entry.inputs))];
  const outputs = [...new Set(entries.map((entry) => entry.output))];
  const capabilities = [...new Set(entries.flatMap((entry) => entry.capabilities))];
  const series = [...new Set(entries.map((entry) => entry.series))].sort((a, b) => a.localeCompare(b));

  function options<T extends string>(values: T[], selected: T[], label: (item: T) => string, update: (next: T[]) => void) {
    return (
      <div className="grid gap-2 px-1">
        {values.map((item) => (
          <Checkbox key={item} checked={selected.includes(item)}
            onChange={(event) => update(event.target.checked ? [...selected, item] : selected.filter((entry) => entry !== item))}>
            <span className="break-words">{label(item)}</span>
          </Checkbox>
        ))}
      </div>
    );
  }

  const groups: AccordionItem[] = [
    { id: "input", title: t("catalog.inputs"), content: options(inputs, value.inputs, (item) => t(flowLabels[item]), (next) => onChange({ ...value, inputs: next })) },
    { id: "output", title: t("catalog.outputs"), content: options(outputs, value.outputs, (item) => t(flowLabels[item]), (next) => onChange({ ...value, outputs: next })) },
    { id: "context", title: t("catalog.contextCapabilities"), content: (
      <div className="grid gap-3">
        <Select value={value.context} label={t("catalog.context")} onChange={(next) => onChange({ ...value, context: next as ModelFacets["context"] })}>
          <SelectOption value="">{t("common.all")}</SelectOption>
          <SelectOption value="under32k">{t("catalog.contextUnder32k")}</SelectOption>
          <SelectOption value="32k">{t("catalog.context32k")}</SelectOption>
          <SelectOption value="128k">{t("catalog.context128k")}</SelectOption>
          <SelectOption value="unknown">{t("catalog.contextUnknown")}</SelectOption>
        </Select>
        {options(capabilities, value.capabilities, tx, (next) => onChange({ ...value, capabilities: next }))}
      </div>
    ) },
    { id: "price", title: t("catalog.prices"), content: (
      <div className="grid gap-2">
        <Select value={value.basis} label={t("catalog.rateBasis")}
          onChange={(next) => onChange({ ...value, basis: next as ModelFacets["basis"], min: "", max: "" })}>
          <SelectOption value="">{t("common.all")}</SelectOption>
          <SelectOption value="tokens">{t("catalog.tokenBasis")}</SelectOption>
          <SelectOption value="call">{t("catalog.callBasis")}</SelectOption>
        </Select>
        {(["min", "max"] as const).map((bound) => {
          const label = t(bound === "min" ? "catalog.priceMin" : "catalog.priceMax");
          return <Input key={bound} type="number" min={0} step="any" inputMode="decimal" disabled={!value.basis}
            label={currency ? `${label} (${currency})` : label} value={value[bound]}
            onChange={(event) => onChange({ ...value, [bound]: event.target.value })} />;
        })}
      </div>
    ) },
    { id: "series", title: t("catalog.series"), content: (
      <Select aria-label={t("catalog.series")} value={value.series} onChange={(next) => onChange({ ...value, series: next })}>
        <SelectOption value="">{t("catalog.seriesAll")}</SelectOption>
        {series.map((item) => <SelectOption key={item} value={item}>{item}</SelectOption>)}
      </Select>
    ) },
  ];
  return (
    <div className="min-w-0 space-y-2">
      {extra}
      <Accordion items={groups} type="multiple" defaultOpenIds={["input", "output"]} />
      {active ? <Button variant="ghost" size="sm" onClick={onReset}>{t("catalog.reset")}</Button> : null}
    </div>
  );
}
