import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { useAdminCatalogText } from "./catalogText";
import type { ReasoningFormState } from "./modelReasoningForm";

export function ModelReasoningSection({
  value,
  autoDetected,
  onChange,
}: {
  value: ReasoningFormState;
  autoDetected: boolean;
  onChange: (next: ReasoningFormState) => void;
}) {
  const tc = useAdminCatalogText();

  return (
    <fieldset className="space-y-3 rounded-md border border-border p-3 sm:col-span-2">
      <legend className="px-1 text-[13px] font-medium text-fg">{tc("modelReasoningLegend")}</legend>
      <Select
        id="model-reasoning-mode"
        label={tc("modelReasoningModeLabel")}
        value={value.mode}
        onChange={(nextMode) => {
          const mode = nextMode === "disabled" ? "disabled" : "passthrough";
          onChange({
            ...value,
            mode,
            ...(mode === "disabled" ? { allowNoThinkingSuffix: false } : {}),
          });
        }}
      >
        <SelectOption value="passthrough">{tc("modelReasoningModePassthrough")}</SelectOption>
        <SelectOption value="disabled">{tc("modelReasoningModeDisabled")}</SelectOption>
      </Select>

      {value.mode === "passthrough" ? (
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
            <Checkbox
              checked={value.supportsReasoning}
              onChange={(e) => {
                const checked = e.target.checked;
                onChange({
                  ...value,
                  supportsReasoning: checked,
                  allowNoThinkingSuffix: checked,
                });
              }}
            >
              {tc("modelReasoningSupportsLabel")}
            </Checkbox>
            <Checkbox
              checked={value.allowNoThinkingSuffix}
              disabled={!value.supportsReasoning}
              onChange={(e) => onChange({ ...value, allowNoThinkingSuffix: e.target.checked })}
            >
              {tc("modelReasoningSuffixLabel")}
            </Checkbox>
          </div>
          {autoDetected ? (
            <p className="m-0 text-[12px] text-fg-2">{tc("modelReasoningAutoDetectedHint")}</p>
          ) : null}
        </div>
      ) : (
        <p className="m-0 text-[12px] text-fg-2">{tc("modelReasoningDisabledHint")}</p>
      )}
    </fieldset>
  );
}
