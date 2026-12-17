import { Input } from "@/components/ui";
import { useChatText } from "@/i18n/chat";

export function PortalPlaygroundControls({
  systemPrompt,
  temperature,
  maxTokens,
  disabled = false,
  onSystemPromptChange,
  onTemperatureChange,
  onMaxTokensChange,
}: {
  systemPrompt: string;
  temperature: string;
  maxTokens: string;
  disabled?: boolean;
  onSystemPromptChange: (value: string) => void;
  onTemperatureChange: (value: string) => void;
  onMaxTokensChange: (value: string) => void;
}) {
  const tChat = useChatText();

  return (
    <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
      <div className="flex flex-col gap-1.5 md:col-span-2">
        <label htmlFor="playground-system" className="text-[12px] font-medium text-secondary">
          {tChat("portal.playgroundSystemPrompt")}
        </label>
        <textarea
          id="playground-system"
          data-testid="playground-system"
          value={systemPrompt}
          onChange={(e) => onSystemPromptChange(e.target.value)}
          placeholder={tChat("portal.playgroundSystemPromptPlaceholder")}
          rows={2}
          disabled={disabled}
          spellCheck={false}
          className="min-h-[64px] w-full resize-y rounded-control border border-hairline bg-panel px-2.5 py-2 text-[14px] text-primary placeholder:text-tertiary transition-colors focus:border-accent focus:outline-none disabled:opacity-50"
        />
      </div>
      <Input
        id="playground-temperature"
        data-testid="playground-temperature"
        label={tChat("portal.playgroundTemperature")}
        type="number"
        inputMode="decimal"
        min={0}
        max={2}
        step={0.1}
        value={temperature}
        onChange={(e) => onTemperatureChange(e.target.value)}
        disabled={disabled}
        className="tabular-mono"
        containerClassName={disabled ? "opacity-60" : undefined}
      />
      <Input
        id="playground-max-tokens"
        data-testid="playground-max-tokens"
        label={tChat("portal.playgroundMaxTokens")}
        type="number"
        inputMode="numeric"
        min={1}
        step={1}
        value={maxTokens}
        onChange={(e) => onMaxTokensChange(e.target.value)}
        placeholder={tChat("portal.playgroundMaxTokensPlaceholder")}
        disabled={disabled}
        className="tabular-mono"
        containerClassName={disabled ? "opacity-60" : undefined}
      />
    </div>
  );
}
