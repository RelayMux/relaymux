import { Badge, Input, ModelVendorIcon } from "@/components/ui";
import { Checkbox, Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { useI18n } from "@/i18n";
import { usePlaygroundText } from "@/i18n/playground";
import {
  AUDIO_OUTPUT_FORMATS,
  MUSIC_AUDIO_FORMATS,
  SPEECH_RESPONSE_FORMATS,
  type AudioFormState,
  type AudioMode,
  type AudioOutputFormat,
  type MusicAudioFormat,
  type SpeechResponseFormat,
} from "./playground-media";
import type { PortalPublicModel } from "./types";

function FieldTag({ required }: { required?: boolean }) {
  const tx = usePlaygroundText();
  return (
    <Badge tone={required ? "accent" : "neutral"} className="text-[11px]">
      {tx(required ? "playground.requiredTag" : "playground.optionalTag")}
    </Badge>
  );
}

export function PortalPlaygroundAudioForm({
  state,
  models,
  effectiveModel,
  disabled,
  onChange,
  onModeChange,
}: {
  state: AudioFormState;
  models: PortalPublicModel[];
  effectiveModel: string;
  disabled: boolean;
  onChange: <K extends keyof AudioFormState>(key: K, value: AudioFormState[K]) => void;
  onModeChange: (mode: AudioMode) => void;
}) {
  const { t } = useI18n();
  const tx = usePlaygroundText();

  const modeHint =
    state.mode === "speech"
      ? tx("playground.audioModeSpeechHint")
      : state.mode === "music"
        ? tx("playground.audioModeMusicHint")
        : tx("playground.audioModeGenerationsHint");

  return (
    <div className="min-w-0 space-y-3">
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Select
          id="playground-audio-mode"
          data-testid="playground-audio-mode"
          label={tx("playground.audioMode")}
          value={state.mode}
          onChange={(value) => onModeChange(value as AudioMode)}
          disabled={disabled}
        >
          <SelectOption value="speech">{tx("playground.audioModeSpeech")}</SelectOption>
          <SelectOption value="music">{tx("playground.audioModeMusic")}</SelectOption>
          <SelectOption value="generations">{tx("playground.audioModeGenerations")}</SelectOption>
        </Select>

        <Select
          id="playground-audio-model"
          data-testid="playground-audio-model"
          label={t("portal.playgroundModel")}
          value={effectiveModel}
          onChange={(value) => onChange("selectedModel", value)}
          disabled={disabled || models.length === 0}
          placeholder={tx("playground.noAudioModels")}
        >
          {models.length === 0 ? (
            <SelectOption value="">{tx("playground.noAudioModels")}</SelectOption>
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
      </div>

      <p className="m-0 text-[12px] text-fg-2" data-testid="playground-audio-mode-hint">
        {modeHint}
      </p>

      {state.mode === "speech" ? (
        <div className="space-y-3" data-testid="playground-audio-form-speech">
          <div className="space-y-1">
            <div className="flex items-center gap-2">
              <label htmlFor="playground-speech-input" className="text-xs font-medium text-fg-2">
                {tx("playground.speechInput")}
              </label>
              <FieldTag required />
            </div>
            <TextArea
              id="playground-speech-input"
              data-testid="playground-speech-input"
              value={state.speechInput}
              onChange={(e) => onChange("speechInput", e.target.value)}
              placeholder={tx("playground.speechInputPlaceholder")}
              rows={3}
              disabled={disabled}
            />
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <Input
              id="playground-speech-voice"
              data-testid="playground-speech-voice"
              label={tx("playground.speechVoice")}
              value={state.speechVoice}
              onChange={(e) => onChange("speechVoice", e.target.value)}
              placeholder={tx("playground.speechVoicePlaceholder")}
              disabled={disabled}
              className="tabular-mono"
            />
            <Select
              id="playground-speech-format"
              data-testid="playground-speech-format"
              label={tx("playground.speechFormat")}
              value={state.speechFormat}
              onChange={(value) => onChange("speechFormat", value as SpeechResponseFormat)}
              disabled={disabled}
            >
              {SPEECH_RESPONSE_FORMATS.map((fmt) => (
                <SelectOption key={fmt} value={fmt}>
                  {fmt}
                </SelectOption>
              ))}
            </Select>
            <Input
              id="playground-speech-speed"
              data-testid="playground-speech-speed"
              label={tx("playground.speechSpeed")}
              type="number"
              inputMode="decimal"
              min={0.25}
              max={4}
              step={0.05}
              value={state.speechSpeed}
              onChange={(e) => onChange("speechSpeed", e.target.value)}
              placeholder={tx("playground.speechSpeedPlaceholder")}
              disabled={disabled}
              className="tabular-mono"
            />
          </div>

          <div className="space-y-1">
            <div className="flex items-center gap-2">
              <label htmlFor="playground-speech-instructions" className="text-xs font-medium text-fg-2">
                {tx("playground.speechInstructions")}
              </label>
              <FieldTag />
            </div>
            <Input
              id="playground-speech-instructions"
              data-testid="playground-speech-instructions"
              value={state.speechInstructions}
              onChange={(e) => onChange("speechInstructions", e.target.value)}
              placeholder={tx("playground.speechInstructionsPlaceholder")}
              disabled={disabled}
            />
          </div>
        </div>
      ) : null}

      {state.mode === "music" ? (
        <div className="space-y-3" data-testid="playground-audio-form-music">
          <div className="space-y-1">
            <div className="flex items-center gap-2">
              <label htmlFor="playground-music-prompt" className="text-xs font-medium text-fg-2">
                {tx("playground.musicPrompt")}
              </label>
              <FieldTag required />
            </div>
            <TextArea
              id="playground-music-prompt"
              data-testid="playground-music-prompt"
              value={state.musicPrompt}
              onChange={(e) => onChange("musicPrompt", e.target.value)}
              placeholder={tx("playground.musicPromptPlaceholder")}
              rows={3}
              disabled={disabled}
            />
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <Input
              id="playground-music-duration"
              data-testid="playground-music-duration"
              label={tx("playground.musicDuration")}
              type="number"
              inputMode="decimal"
              min={1}
              step={1}
              value={state.musicDuration}
              onChange={(e) => onChange("musicDuration", e.target.value)}
              placeholder={tx("playground.musicDurationPlaceholder")}
              disabled={disabled}
              className="tabular-mono"
            />
            <Select
              id="playground-music-format"
              data-testid="playground-music-format"
              label={tx("playground.musicFormat")}
              value={state.musicFormat}
              onChange={(value) => onChange("musicFormat", value as MusicAudioFormat)}
              disabled={disabled}
            >
              {MUSIC_AUDIO_FORMATS.map((fmt) => (
                <SelectOption key={fmt} value={fmt}>
                  {fmt}
                </SelectOption>
              ))}
            </Select>
            <div className="flex items-end pb-1">
              <Checkbox
                id="playground-music-instrumental"
                data-testid="playground-music-instrumental"
                checked={state.musicInstrumental}
                onChange={(e) => onChange("musicInstrumental", e.target.checked)}
                disabled={disabled}
              >
                {tx("playground.musicInstrumental")}
              </Checkbox>
            </div>
          </div>

          {!state.musicInstrumental ? (
            <div className="space-y-1">
              <div className="flex items-center gap-2">
                <label htmlFor="playground-music-lyrics" className="text-xs font-medium text-fg-2">
                  {tx("playground.musicLyrics")}
                </label>
                <FieldTag />
              </div>
              <TextArea
                id="playground-music-lyrics"
                data-testid="playground-music-lyrics"
                value={state.musicLyrics}
                onChange={(e) => onChange("musicLyrics", e.target.value)}
                placeholder={tx("playground.musicLyricsPlaceholder")}
                rows={3}
                disabled={disabled}
              />
            </div>
          ) : null}
        </div>
      ) : null}

      {state.mode === "generations" ? (
        <div className="space-y-3" data-testid="playground-audio-form-generations">
          <div className="space-y-1">
            <div className="flex items-center gap-2">
              <label htmlFor="playground-audiogen-text" className="text-xs font-medium text-fg-2">
                {tx("playground.audioGenText")}
              </label>
              <FieldTag required />
            </div>
            <TextArea
              id="playground-audiogen-text"
              data-testid="playground-audiogen-text"
              value={state.genText}
              onChange={(e) => onChange("genText", e.target.value)}
              placeholder={tx("playground.audioGenTextPlaceholder")}
              rows={3}
              disabled={disabled}
            />
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <Select
              id="playground-audiogen-format"
              data-testid="playground-audiogen-format"
              label={tx("playground.audioGenFormat")}
              value={state.genFormat}
              onChange={(value) => onChange("genFormat", value as AudioOutputFormat)}
              disabled={disabled}
            >
              {AUDIO_OUTPUT_FORMATS.map((fmt) => (
                <SelectOption key={fmt} value={fmt}>
                  {fmt === "mp3" ? tx("playground.audioGenFormatRecommended") : fmt}
                </SelectOption>
              ))}
            </Select>

            <Input
              id="playground-audiogen-ref-audio"
              data-testid="playground-audiogen-ref-audio"
              label={tx("playground.audioGenRefAudio")}
              type="url"
              value={state.genRefAudioUrl}
              onChange={(e) => onChange("genRefAudioUrl", e.target.value)}
              placeholder={tx("playground.audioGenRefAudioPlaceholder")}
              disabled={disabled}
              className="tabular-mono"
            />

            <Input
              id="playground-audiogen-ref-video"
              data-testid="playground-audiogen-ref-video"
              label={tx("playground.audioGenRefVideo")}
              type="url"
              value={state.genRefVideoUrl}
              onChange={(e) => onChange("genRefVideoUrl", e.target.value)}
              placeholder={tx("playground.audioGenRefVideoPlaceholder")}
              disabled={disabled}
              className="tabular-mono"
            />
          </div>
        </div>
      ) : null}
    </div>
  );
}
