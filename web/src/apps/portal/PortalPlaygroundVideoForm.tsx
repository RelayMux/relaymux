import { ShieldCheck } from "lucide-react";
import { Badge, Input, ModelVendorIcon } from "@/components/ui";
import { Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { useI18n } from "@/i18n";
import { usePlaygroundText } from "@/i18n/playground";
import type { VideoFormState } from "./playground-media";
import type { PortalPublicModel } from "./types";

function FieldTag({ required }: { required?: boolean }) {
  const tx = usePlaygroundText();
  return (
    <Badge tone={required ? "accent" : "neutral"} className="text-[11px]">
      {tx(required ? "playground.requiredTag" : "playground.optionalTag")}
    </Badge>
  );
}

export function PortalPlaygroundVideoForm({
  state,
  models,
  effectiveModel,
  disabled,
  onChange,
}: {
  state: VideoFormState;
  models: PortalPublicModel[];
  effectiveModel: string;
  disabled: boolean;
  onChange: <K extends keyof VideoFormState>(key: K, value: VideoFormState[K]) => void;
}) {
  const { t } = useI18n();
  const tx = usePlaygroundText();

  return (
    <div className="min-w-0 space-y-3">
      <Select
        id="playground-video-model"
        data-testid="playground-video-model"
        label={t("portal.playgroundModel")}
        value={effectiveModel}
        onChange={(value) => onChange("selectedModel", value)}
        disabled={disabled || models.length === 0}
        placeholder={tx("playground.noVideoModels")}
        className="w-full md:max-w-md"
      >
        {models.length === 0 ? (
          <SelectOption value="">{tx("playground.noVideoModels")}</SelectOption>
        ) : (
          models.map((model) => (
            <SelectOption key={model.id} value={model.id}>
              <span className="inline-flex min-w-0 items-center gap-2">
                <ModelVendorIcon modelId={model.id} displayName={model.display_name} size="sm" />
                <span className="truncate">{model.id}</span>
              </span>
            </SelectOption>
          ))
        )}
      </Select>

      <p className="m-0 text-[12px] text-fg-2">{tx("playground.videoHint")}</p>

      <div className="space-y-1">
        <div className="flex items-center gap-2">
          <label htmlFor="playground-video-prompt" className="text-xs font-medium text-fg-2">
            {tx("playground.videoPrompt")}
          </label>
          <FieldTag required />
        </div>
        <TextArea
          id="playground-video-prompt"
          data-testid="playground-video-prompt"
          value={state.prompt}
          onChange={(e) => onChange("prompt", e.target.value)}
          placeholder={tx("playground.videoPromptPlaceholder")}
          rows={3}
          disabled={disabled}
        />
      </div>

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
        <div className="space-y-1">
          <div className="flex items-center gap-2">
            <label htmlFor="playground-video-seconds" className="text-xs font-medium text-fg-2">
              {tx("playground.videoSeconds")}
            </label>
            <FieldTag />
          </div>
          <Input
            id="playground-video-seconds"
            data-testid="playground-video-seconds"
            type="number"
            inputMode="numeric"
            min={1}
            step={1}
            value={state.seconds}
            onChange={(e) => onChange("seconds", e.target.value)}
            placeholder={tx("playground.videoSecondsPlaceholder")}
            disabled={disabled}
            className="tabular-mono"
          />
        </div>

        <div className="space-y-1">
          <div className="flex items-center gap-2">
            <label htmlFor="playground-video-size" className="text-xs font-medium text-fg-2">
              {tx("playground.videoSize")}
            </label>
            <FieldTag />
          </div>
          <Input
            id="playground-video-size"
            data-testid="playground-video-size"
            value={state.size}
            onChange={(e) => onChange("size", e.target.value)}
            placeholder={tx("playground.videoSizePlaceholder")}
            disabled={disabled}
            className="tabular-mono"
          />
        </div>

        <div className="space-y-1">
          <div className="flex items-center gap-2">
            <label htmlFor="playground-video-ref-image" className="text-xs font-medium text-fg-2">
              {tx("playground.videoRefImage")}
            </label>
            <FieldTag />
          </div>
          <Input
            id="playground-video-ref-image"
            data-testid="playground-video-ref-image"
            type="url"
            value={state.referenceImageUrl}
            onChange={(e) => onChange("referenceImageUrl", e.target.value)}
            placeholder={tx("playground.videoRefImagePlaceholder")}
            disabled={disabled}
            className="tabular-mono"
          />
        </div>
      </div>

      <div className="flex items-start gap-2 rounded-md bg-surface px-3 py-2 text-[12px] text-fg-2">
        <ShieldCheck className="mt-0.5 h-3.5 w-3.5 shrink-0 text-primary" />
        <span>{tx("playground.videoSecurityNote")}</span>
      </div>
    </div>
  );
}
