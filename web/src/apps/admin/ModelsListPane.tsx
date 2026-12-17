import { Search } from "lucide-react";
import { Badge, Button, Input, StatusDot } from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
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
    <div className="flex h-full min-h-0 flex-col">
      <div className="space-y-3 border-b border-arco-border-2 p-4">
        <div className="text-[12px] font-medium text-arco-text-3">
          {ta("modelLabel")}
        </div>
        <Input
          id="models-filter-query"
          value={query}
          onChange={(e) => onQueryChange(e.target.value)}
          placeholder={ta("modelsFilterPlaceholder")}
          leadingIcon={<Search className="h-3.5 w-3.5" />}
        />
        <Select
          id="models-filter-modality"
          label={ta("modalityLabel")}
          value={modality}
          onChange={onModalityChange}
        >
          {MODALITY_OPTIONS.map((mod) => (
            <SelectOption key={mod} value={mod}>
              {ta(MODALITY_KEYS[mod])}
            </SelectOption>
          ))}
        </Select>
      </div>

      <div className="min-h-0 flex-1 space-y-1 overflow-y-auto p-2">
        {models.map((m) => {
          const selected = m.id === activeModelId;
          return (
            <Button
              key={m.id}
              type="button"
              variant={selected ? "secondary" : "ghost"}
              aria-pressed={selected}
              onClick={() => onSelectModel(m.id)}
              className="w-full justify-between"
            >
              <span className="flex min-w-0 items-center gap-2">
                <StatusDot tone={m.enabled ? "healthy" : "neutral"} />
                <span className="truncate text-[14px] font-medium tabular-mono">{m.id}</span>
              </span>
              <Badge>{adminModalityLabel(ta, m.modality)}</Badge>
            </Button>
          );
        })}
        {models.length === 0 ? (
          <div className="p-5 text-center text-[14px] text-arco-text-3">{ta("modelsEmptyFilter")}</div>
        ) : null}
      </div>
    </div>
  );
}
