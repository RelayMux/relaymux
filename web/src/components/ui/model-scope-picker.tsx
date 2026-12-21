import { ChevronDown, ChevronRight, Plus, Search, X } from "lucide-react";
import { useId, useMemo, useState } from "react";
import { useI18n } from "@/i18n";
import type { MessageKey } from "@/i18n/en";
import { cn } from "@/lib/cn";
import { RadioGroup, RadioGroupItem } from "./selection-controls";
import { Tooltip } from "./tooltip";
import { Badge } from "./badge";
import { Button } from "./button";
import { Checkbox } from "./form-controls";
import { Input } from "./input";

export interface ModelScopeOption {
  id: string;
  displayName?: string;
  modality?: string;
  accessMode?: string;
}

const MODALITY_KEYS: ReadonlyArray<{ value: string; labelKey: MessageKey }> = [
  { value: "all", labelKey: "modelScope.modalityAll" },
  { value: "llm", labelKey: "modelScope.modalityLlm" },
  { value: "image", labelKey: "modelScope.modalityImage" },
  { value: "video", labelKey: "modelScope.modalityVideo" },
  { value: "audio", labelKey: "modelScope.modalityAudio" },
  { value: "embedding", labelKey: "modelScope.modalityEmbedding" },
  { value: "rerank", labelKey: "modelScope.modalityRerank" },
];

const INITIAL_VISIBLE_LIMIT = 120;

function normalizePatterns(patterns: string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of patterns) {
    const item = raw.trim();
    if (!item || seen.has(item)) continue;
    seen.add(item);
    out.push(item);
  }
  return out;
}

function isWildcardAll(patterns: string[]): boolean {
  const clean = normalizePatterns(patterns);
  return clean.length === 0 || (clean.length === 1 && clean[0] === "*");
}

function matchGlobPattern(pattern: string, target: string): boolean {
  if (pattern === "*") return true;
  if (!pattern.includes("*") && !pattern.includes("?")) return pattern === target;
  const escaped = pattern
    .replace(/[.+^${}()|[\]\\]/g, "\\$&")
    .replace(/\*/g, ".*")
    .replace(/\?/g, ".");
  return new RegExp(`^${escaped}$`).test(target);
}

function extractFamilies(models: ModelScopeOption[]): Array<{ pattern: string; count: number }> {
  const counts = new Map<string, number>();
  for (const m of models) {
    const id = m.id.trim();
    if (!id) continue;
    const slashIdx = id.indexOf("/");
    const dashIdx = id.indexOf("-");
    let prefix = "";
    if (slashIdx > 0) {
      prefix = `${id.slice(0, slashIdx)}/*`;
    } else if (dashIdx > 0) {
      prefix = `${id.slice(0, dashIdx)}-*`;
    }
    if (!prefix) continue;
    counts.set(prefix, (counts.get(prefix) ?? 0) + 1);
  }
  return [...counts.entries()]
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .slice(0, 8)
    .map(([pattern, count]) => ({ pattern, count }));
}

function modalityLabel(modality: string | undefined, t: (k: MessageKey) => string): string {
  const key = (modality || "").toLowerCase();
  const found = MODALITY_KEYS.find((m) => m.value === key);
  return found ? t(found.labelKey) : modality || "";
}

export function ModelScopePicker({
  id,
  label,
  models,
  value,
  onChange,
  disabled = false,
  className,
}: {
  id?: string;
  label?: string;
  models: ModelScopeOption[];
  value: string[];
  onChange: (next: string[]) => void;
  disabled?: boolean;
  className?: string;
}) {
  const { t } = useI18n();
  const fallbackId = useId();
  const fieldId = id ?? fallbackId;

  const cleanValue = useMemo(() => normalizePatterns(value), [value]);
  const [mode, setMode] = useState<"all" | "specific">(() =>
    isWildcardAll(cleanValue) ? "all" : "specific",
  );
  const [savedSpecific, setSavedSpecific] = useState<string[]>(() =>
    isWildcardAll(cleanValue) ? [] : cleanValue.filter((p) => p !== "*"),
  );
  const [query, setQuery] = useState("");
  const [modality, setModality] = useState("all");
  const [showAllMatches, setShowAllMatches] = useState(false);
  const [customOpen, setCustomOpen] = useState(false);
  const [customInput, setCustomInput] = useState("");

  const effectiveMode: "all" | "specific" =
    !isWildcardAll(cleanValue) ? "specific" : mode;
  const activePatterns = useMemo(
    () => (effectiveMode === "all" ? [] : cleanValue.filter((p) => p !== "*")),
    [cleanValue, effectiveMode],
  );
  const activeSet = useMemo(() => new Set(activePatterns), [activePatterns]);
  const wildcardPatterns = useMemo(
    () => activePatterns.filter((p) => p.includes("*") || p.includes("?")),
    [activePatterns],
  );

  const availableModalities = useMemo(() => {
    const present = new Set(models.map((m) => (m.modality || "").toLowerCase()).filter(Boolean));
    return MODALITY_KEYS.filter((m) => m.value === "all" || present.has(m.value));
  }, [models]);

  const families = useMemo(() => extractFamilies(models), [models]);

  const filteredModels = useMemo(() => {
    const q = query.trim().toLowerCase();
    return models.filter((m) => {
      const modOk = modality === "all" || (m.modality || "").toLowerCase() === modality;
      const qOk =
        !q ||
        m.id.toLowerCase().includes(q) ||
        (m.displayName || "").toLowerCase().includes(q);
      return modOk && qOk;
    });
  }, [models, query, modality]);

  const visibleModels = showAllMatches
    ? filteredModels
    : filteredModels.slice(0, INITIAL_VISIBLE_LIMIT);

  function commitSpecific(next: string[]) {
    const cleaned = normalizePatterns(next.filter((p) => p !== "*"));
    setSavedSpecific(cleaned);
    onChange(cleaned);
  }

  function handleModeChange(next: string) {
    if (next === "all") {
      setMode("all");
      if (activePatterns.length > 0) setSavedSpecific(activePatterns);
      onChange(["*"]);
      return;
    }
    setMode("specific");
    onChange(savedSpecific);
  }

  function togglePattern(pattern: string) {
    if (activeSet.has(pattern)) {
      commitSpecific(activePatterns.filter((p) => p !== pattern));
    } else {
      commitSpecific([...activePatterns, pattern]);
    }
  }

  function selectFiltered() {
    commitSpecific([...activePatterns, ...filteredModels.map((m) => m.id)]);
  }

  function clearSpecific() {
    commitSpecific([]);
  }

  function addCustomRule() {
    const parts = customInput
      .split(",")
      .map((s) => s.trim())
      .filter((s) => Boolean(s) && s !== "*");
    if (parts.length === 0) return;
    commitSpecific([...activePatterns, ...parts]);
    setCustomInput("");
  }

  const knownModelIds = useMemo(() => new Set(models.map((m) => m.id)), [models]);
  const ruleChips = useMemo(
    () =>
      activePatterns.filter(
        (p) => p.includes("*") || p.includes("?") || !knownModelIds.has(p),
      ),
    [activePatterns, knownModelIds],
  );

  return (
    <div
      id={fieldId}
      data-testid="model-scope-picker"
      className={cn("flex min-w-0 flex-col gap-2", className)}
    >
      {label ? (
        <span className="text-[14px] leading-[1.5715] text-arco-text-2">{label}</span>
      ) : null}

      <RadioGroup
        orientation="horizontal"
        disabled={disabled}
        value={effectiveMode}
        onValueChange={handleModeChange}
        className="w-fit flex-row flex-wrap"
      >
        <RadioGroupItem value="all" data-testid="model-scope-mode-all">
          {t("modelScope.allPublic")}
        </RadioGroupItem>
        <RadioGroupItem value="specific" data-testid="model-scope-mode-specific">
          {t("modelScope.specific")}
        </RadioGroupItem>
      </RadioGroup>

      {effectiveMode === "all" ? (
        <p className="text-[12px] text-arco-text-3">{t("modelScope.allHint")}</p>
      ) : (
        <div className="space-y-2.5 rounded-arco-large border border-arco-border-2 bg-arco-bg-2 p-3">
          <div className="flex flex-wrap items-center gap-2">
            <Input
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setShowAllMatches(false);
              }}
              placeholder={t("modelScope.searchPlaceholder")}
              leadingIcon={<Search className="h-3.5 w-3.5" />}
              disabled={disabled}
              containerClassName="min-w-[180px] flex-1"
              data-testid="model-scope-search"
            />
            {availableModalities.length > 2 ? (
              <div className="flex flex-wrap items-center gap-1">
                {availableModalities.map((opt) => (
                  <Button
                    key={opt.value}
                    type="button"
                    size="sm"
                    variant={modality === opt.value ? "secondary" : "ghost"}
                    disabled={disabled}
                    onClick={() => {
                      setModality(opt.value);
                      setShowAllMatches(false);
                    }}
                  >
                    {t(opt.labelKey)}
                  </Button>
                ))}
              </div>
            ) : null}
          </div>

          {families.length > 0 ? (
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-[12px] text-arco-text-3">{t("modelScope.familyHint")}:</span>
              {families.map((fam) => {
                const active = activeSet.has(fam.pattern);
                return (
                  <Button
                    key={fam.pattern}
                    type="button"
                    size="sm"
                    variant={active ? "primary" : "secondary"}
                    disabled={disabled}
                    onClick={() => togglePattern(fam.pattern)}
                    className="h-6 px-2 text-[12px] tabular-mono"
                  >
                    {fam.pattern}
                  </Button>
                );
              })}
            </div>
          ) : null}

          <div className="flex flex-wrap items-center justify-between gap-2 border-y border-arco-border-1 py-1.5 text-[12px]">
            <span className="font-medium text-arco-text-2 tabular-mono">
              {t("modelScope.selectedCount").replace("{count}", String(activePatterns.length))}
            </span>
            <div className="flex items-center gap-1.5">
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={disabled || filteredModels.length === 0}
                onClick={selectFiltered}
              >
                {t("modelScope.selectFiltered")}
              </Button>
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={disabled || activePatterns.length === 0}
                onClick={clearSpecific}
              >
                {t("modelScope.clearAll")}
              </Button>
            </div>
          </div>

          {ruleChips.length > 0 ? (
            <div className="flex flex-wrap items-center gap-1.5">
              {ruleChips.map((pattern) => (
                <Badge key={pattern} tone="accent" className="gap-1 tabular-mono">
                  <span>{pattern}</span>
                  {!disabled ? (
                    <button
                      type="button"
                      aria-label={`${t("modelScope.removeRule")} ${pattern}`}
                      onClick={() => togglePattern(pattern)}
                      className="inline-flex items-center text-current opacity-75 hover:opacity-100"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  ) : null}
                </Badge>
              ))}
            </div>
          ) : null}

          <div className="max-h-[220px] overflow-y-auto rounded-arco-medium border border-arco-border-1 bg-arco-bg-1 divide-y divide-arco-border-1">
            {visibleModels.length === 0 ? (
              <div className="px-3 py-6 text-center text-[13px] text-arco-text-3">
                {t("modelScope.noMatches")}
              </div>
            ) : (
              visibleModels.map((model) => {
                const exactSelected = activeSet.has(model.id);
                const matchedWildcard = !exactSelected
                  ? wildcardPatterns.find((p) => matchGlobPattern(p, model.id))
                  : undefined;
                const checked = exactSelected || Boolean(matchedWildcard);
                return (
                  <label
                    key={model.id}
                    className="flex cursor-pointer items-center justify-between gap-2 px-3 py-2 text-[13px] transition-colors hover:bg-arco-fill-2"
                  >
                    <div className="flex min-w-0 items-center gap-2">
                      <Checkbox
                        checked={checked}
                        disabled={disabled || Boolean(matchedWildcard)}
                        onChange={() => togglePattern(model.id)}
                      />
                      <div className="min-w-0">
                        <div className="truncate font-medium text-arco-text-1">{model.id}</div>
                        {model.displayName && model.displayName !== model.id ? (
                          <div className="truncate text-[12px] text-arco-text-3">
                            {model.displayName}
                          </div>
                        ) : null}
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      {matchedWildcard ? (
                        <Badge tone="accent" className="text-[12px] tabular-mono">
                          {t("modelScope.coveredBy").replace("{pattern}", matchedWildcard)}
                        </Badge>
                      ) : null}
                      {model.accessMode === "whitelist_only" ? (
                        <Badge tone="warning" className="text-[12px]">
                          {t("modelScope.whitelistTag")}
                        </Badge>
                      ) : null}
                      {model.modality ? (
                        <Badge className="text-[12px]">
                          {modalityLabel(model.modality, t)}
                        </Badge>
                      ) : null}
                    </div>
                  </label>
                );
              })
            )}
            {!showAllMatches && filteredModels.length > INITIAL_VISIBLE_LIMIT ? (
              <div className="p-2 text-center">
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  onClick={() => setShowAllMatches(true)}
                >
                  {t("modelScope.showAll").replace("{count}", String(filteredModels.length))}
                </Button>
              </div>
            ) : null}
          </div>

          <div>
            <Button
              type="button"
              size="sm"
              variant="ghost"
              disabled={disabled}
              onClick={() => setCustomOpen((prev) => !prev)}
              className="px-1 text-[12px] text-arco-text-2"
            >
              {customOpen ? (
                <ChevronDown className="h-3.5 w-3.5" />
              ) : (
                <ChevronRight className="h-3.5 w-3.5" />
              )}
              <span>{t("modelScope.customRuleToggle")}</span>
            </Button>
            {customOpen ? (
              <div className="mt-1.5 flex items-center gap-2">
                <Input
                  value={customInput}
                  onChange={(e) => setCustomInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") {
                      e.preventDefault();
                      e.stopPropagation();
                      addCustomRule();
                    }
                  }}
                  placeholder={t("modelScope.customRulePlaceholder")}
                  disabled={disabled}
                  className="tabular-mono"
                  containerClassName="flex-1"
                />
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  disabled={disabled || !customInput.trim()}
                  onClick={addCustomRule}
                >
                  <Plus className="h-3.5 w-3.5" />
                  <span>{t("modelScope.customRuleAdd")}</span>
                </Button>
              </div>
            ) : null}
          </div>
        </div>
      )}
    </div>
  );
}

export function ModelScopeSummary({ patterns }: { patterns: string[] }) {
  const { t } = useI18n();
  const clean = normalizePatterns(patterns);
  if (isWildcardAll(clean)) {
    return <span className="text-[13px] text-arco-text-2">{t("modelScope.summaryAll")}</span>;
  }
  if (clean.length <= 2) {
    return (
      <span className="text-[12px] text-arco-text-2 tabular-mono">
        {clean.join(", ")}
      </span>
    );
  }
  return (
    <Tooltip content={clean.join(", ")}>
      <span className="inline-flex cursor-default items-center gap-1.5 text-[12px] text-arco-text-2">
        <Badge tone="accent" className="text-[12px]">
          {t("modelScope.summaryCount").replace("{count}", String(clean.length))}
        </Badge>
        <span className="max-w-[160px] truncate tabular-mono">{clean.slice(0, 2).join(", ")}</span>
      </span>
    </Tooltip>
  );
}
