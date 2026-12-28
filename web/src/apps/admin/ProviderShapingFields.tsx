import { Input } from "@/components/ui";
import { useAdminCatalogText } from "./catalogText";

export interface ProviderShapingState {
  rpmLimit: string;
  tpmLimit: string;
  maxQueueWaitMs: string;
  maxQueueDepth: string;
}

export function ProviderShapingFields({
  value,
  onChange,
}: {
  value: ProviderShapingState;
  onChange: (next: ProviderShapingState) => void;
}) {
  const tc = useAdminCatalogText();

  return (
    <fieldset className="grid grid-cols-1 gap-3 rounded-md border border-border p-3 sm:col-span-2 sm:grid-cols-2">
      <legend className="px-1 text-[13px] font-medium text-fg">{tc("providerShapingLegend")}</legend>
      <p className="m-0 text-[12px] text-fg-2 sm:col-span-2">{tc("providerShapingHint")}</p>
      <Input
        id="provider-rpm-limit"
        label={tc("providerRpmLimitLabel")}
        type="number"
        min={0}
        value={value.rpmLimit}
        onChange={(e) => onChange({ ...value, rpmLimit: e.target.value })}
        placeholder="0"
        className="tabular-mono"
      />
      <Input
        id="provider-tpm-limit"
        label={tc("providerTpmLimitLabel")}
        type="number"
        min={0}
        value={value.tpmLimit}
        onChange={(e) => onChange({ ...value, tpmLimit: e.target.value })}
        placeholder="0"
        className="tabular-mono"
      />
      <Input
        id="provider-queue-wait-ms"
        label={tc("providerQueueWaitMsLabel")}
        type="number"
        min={0}
        max={10000}
        value={value.maxQueueWaitMs}
        onChange={(e) => onChange({ ...value, maxQueueWaitMs: e.target.value })}
        placeholder="0"
        className="tabular-mono"
      />
      <Input
        id="provider-queue-depth"
        label={tc("providerQueueDepthLabel")}
        type="number"
        min={0}
        max={2000}
        value={value.maxQueueDepth}
        onChange={(e) => onChange({ ...value, maxQueueDepth: e.target.value })}
        placeholder="0"
        className="tabular-mono"
      />
    </fieldset>
  );
}
