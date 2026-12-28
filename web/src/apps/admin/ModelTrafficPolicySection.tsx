import { useState } from "react";
import { Button, Input } from "@/components/ui";
import { useAdminCatalogText } from "./catalogText";
import {
  hasCustomTrafficPolicy,
  type ModelTrafficPolicyFormState,
  type TierTrafficOverrideRow,
} from "./modelTrafficPolicyForm";

export function ModelTrafficPolicySection({
  value,
  onChange,
}: {
  value: ModelTrafficPolicyFormState;
  onChange: (next: ModelTrafficPolicyFormState) => void;
}) {
  const tc = useAdminCatalogText();
  const configured = hasCustomTrafficPolicy(value);
  const [expanded, setExpanded] = useState(configured);

  function updateRow(index: number, patch: Partial<TierTrafficOverrideRow>) {
    const nextRows = value.tierOverrides.map((row, i) => (i === index ? { ...row, ...patch } : row));
    onChange({ ...value, tierOverrides: nextRows });
  }

  function addRow() {
    onChange({
      ...value,
      tierOverrides: [
        ...value.tierOverrides,
        { tierSlug: "", userMaxConcurrency: "", userRpmLimit: "", userTpmLimit: "", userQueueWaitMs: "" },
      ],
    });
  }

  function removeRow(index: number) {
    onChange({ ...value, tierOverrides: value.tierOverrides.filter((_, i) => i !== index) });
  }

  return (
    <fieldset className="space-y-3 rounded-md border border-border p-3 sm:col-span-2">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <legend className="px-1 text-[13px] font-medium text-fg">{tc("modelTrafficLegend")}</legend>
          {configured ? (
            <span className="rounded bg-accent-bg px-1.5 py-0.5 text-[11px] font-medium text-accent-fg">
              {tc("modelTrafficCustomizedBadge")}
            </span>
          ) : null}
        </div>
        <Button type="button" variant="ghost" size="sm" onClick={() => setExpanded((prev) => !prev)}>
          {expanded ? tc("modelTrafficHideBtn") : tc("modelTrafficShowBtn")}
        </Button>
      </div>
      <p className="m-0 text-[12px] text-fg-2">{tc("modelTrafficHint")}</p>

      {expanded ? (
        <div className="space-y-3 pt-1">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Input
              id="model-traffic-conc"
              label={tc("modelTrafficUserConc")}
              type="number"
              min={0}
              value={value.userMaxConcurrency}
              onChange={(e) => onChange({ ...value, userMaxConcurrency: e.target.value })}
              placeholder={tc("trafficInheritPlaceholder")}
              className="tabular-mono"
            />
            <Input
              id="model-traffic-rpm"
              label={tc("modelTrafficUserRpm")}
              type="number"
              min={0}
              value={value.userRpmLimit}
              onChange={(e) => onChange({ ...value, userRpmLimit: e.target.value })}
              placeholder={tc("trafficInheritPlaceholder")}
              className="tabular-mono"
            />
            <Input
              id="model-traffic-tpm"
              label={tc("modelTrafficUserTpm")}
              type="number"
              min={0}
              value={value.userTpmLimit}
              onChange={(e) => onChange({ ...value, userTpmLimit: e.target.value })}
              placeholder={tc("trafficUnlimitedPlaceholder")}
              className="tabular-mono"
            />
            <Input
              id="model-traffic-queue-wait"
              label={tc("modelTrafficQueueWaitMs")}
              type="number"
              min={0}
              max={10000}
              value={value.userQueueWaitMs}
              onChange={(e) => onChange({ ...value, userQueueWaitMs: e.target.value })}
              placeholder="0"
              className="tabular-mono"
            />
            <Input
              id="model-traffic-retry-times"
              label={tc("modelTrafficRetryTimes")}
              type="number"
              min={0}
              max={3}
              value={value.retryTimes}
              onChange={(e) => onChange({ ...value, retryTimes: e.target.value })}
              placeholder="0"
              className="tabular-mono"
            />
            <Input
              id="model-traffic-retry-backoff"
              label={tc("modelTrafficRetryBackoffMs")}
              type="number"
              min={0}
              max={2000}
              value={value.retryBackoffMs}
              onChange={(e) => onChange({ ...value, retryBackoffMs: e.target.value })}
              placeholder="250"
              className="tabular-mono"
            />
          </div>

          <div className="space-y-2 border-t border-border pt-2">
            <div className="flex items-center justify-between">
              <span className="text-[12px] font-medium text-fg">{tc("modelTrafficTierOverridesLabel")}</span>
              <Button type="button" variant="ghost" size="sm" onClick={addRow}>
                {tc("modelTrafficAddTierBtn")}
              </Button>
            </div>
            {value.tierOverrides.map((row, idx) => (
              <div key={idx} className="grid grid-cols-2 gap-2 rounded border border-border p-2 sm:grid-cols-6">
                <Input
                  id={`model-tier-slug-${idx}`}
                  label={tc("modelTrafficTierSlug")}
                  value={row.tierSlug}
                  onChange={(e) => updateRow(idx, { tierSlug: e.target.value })}
                  placeholder="pro"
                  className="tabular-mono"
                />
                <Input
                  id={`model-tier-conc-${idx}`}
                  label={tc("modelTrafficTierConc")}
                  type="number"
                  min={0}
                  value={row.userMaxConcurrency}
                  onChange={(e) => updateRow(idx, { userMaxConcurrency: e.target.value })}
                  className="tabular-mono"
                />
                <Input
                  id={`model-tier-rpm-${idx}`}
                  label={tc("modelTrafficTierRpm")}
                  type="number"
                  min={0}
                  value={row.userRpmLimit}
                  onChange={(e) => updateRow(idx, { userRpmLimit: e.target.value })}
                  className="tabular-mono"
                />
                <Input
                  id={`model-tier-tpm-${idx}`}
                  label={tc("modelTrafficTierTpm")}
                  type="number"
                  min={0}
                  value={row.userTpmLimit}
                  onChange={(e) => updateRow(idx, { userTpmLimit: e.target.value })}
                  className="tabular-mono"
                />
                <Input
                  id={`model-tier-wait-${idx}`}
                  label={tc("modelTrafficTierWait")}
                  type="number"
                  min={0}
                  max={10000}
                  value={row.userQueueWaitMs}
                  onChange={(e) => updateRow(idx, { userQueueWaitMs: e.target.value })}
                  className="tabular-mono"
                />
                <div className="flex items-end">
                  <Button type="button" variant="ghost" size="sm" onClick={() => removeRow(idx)}>
                    {tc("modelTrafficRemoveTierBtn")}
                  </Button>
                </div>
              </div>
            ))}
          </div>
        </div>
      ) : null}
    </fieldset>
  );
}
