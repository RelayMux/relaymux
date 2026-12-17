import { Search } from "lucide-react";
import { Badge, Input, StatusDot } from "@/components/ui";
import { cn } from "@/lib/cn";
import { adminModalityLabel } from "./adminEnums";
import type { AdminMessageKey } from "./i18n";
import type { AdminModel } from "./types";

const MODALITY_OPTIONS = ["All", "LLM", "Image", "Video", "Audio"] as const;
const MODALITY_KEYS: Record<(typeof MODALITY_OPTIONS)[number], AdminMessageKey> = {
  All: "modalityAll",
  LLM: "modalityLlm",
  Image: "modalityImageLabel",
  Video: "modalityVideoLabel",
  Audio: "modalityAudioLabel",
};

export function ModelsListPane({
  ta,
  query,
  onQueryChange,
  modality,
  onModalityChange,
  models,
  activeModelId,
  onSelectModel,
}: {
  ta: (key: AdminMessageKey) => string;
  query: string;
  onQueryChange: (value: string) => void;
  modality: string;
  onModalityChange: (value: string) => void;
  models: AdminModel[];
  activeModelId?: string;
  onSelectModel: (id: string) => void;
}) {
  return (
    <div className="flex h-full flex-col">
      <div className="space-y-2.5 border-b border-hairline p-4">
        <Input
          value={query}
          onChange={(e) => onQueryChange(e.target.value)}
          placeholder={ta("modelsFilterPlaceholder")}
          leadingIcon={<Search className="h-3.5 w-3.5" />}
        />
        <div className="flex flex-wrap gap-1">
          {MODALITY_OPTIONS.map((mod) => (
            <button
              key={mod}
              type="button"
              onClick={() => onModalityChange(mod)}
              className={cn(
                "h-9 rounded-control border px-3 text-[12px] font-medium transition-colors cursor-pointer",
                modality === mod
                  ? "border-strong bg-elevated text-primary"
                  : "border-transparent text-secondary hover:bg-elevated hover:text-primary",
              )}
            >
              {ta(MODALITY_KEYS[mod])}
            </button>
          ))}
        </div>
      </div>

      <div className="divide-y divide-hairline">
        {models.map((m) => {
          const selected = m.id === activeModelId;
          return (
            <button
              key={m.id}
              type="button"
              onClick={() => onSelectModel(m.id)}
              className={cn(
                "flex w-full items-center justify-between gap-2 px-3 py-2.5 text-left transition-colors cursor-pointer",
                selected ? "border-l-2 border-l-accent bg-elevated" : "hover:bg-elevated",
              )}
            >
              <div className="flex min-w-0 items-center gap-2">
                <StatusDot tone={m.enabled ? "healthy" : "neutral"} />
                <span className="truncate text-[14px] font-medium text-primary tabular-mono">{m.id}</span>
              </div>
              <Badge>{adminModalityLabel(ta, m.modality)}</Badge>
            </button>
          );
        })}
        {models.length === 0 ? <div className="p-5 text-[14px] text-tertiary">{ta("modelsEmptyFilter")}</div> : null}
      </div>
    </div>
  );
}
