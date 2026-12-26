import { Check, ChevronDown, ChevronUp } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { Badge, Button, ModelVendorIcon, Panel } from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { useOnboardingText } from "@/i18n/onboarding";
import { apiRequest } from "@/lib/api";
import type {
  ConsoleConfig,
  PortalApiKey,
  PortalOverview,
  PortalPublicModel,
} from "./types";

const COLLAPSED_KEY = "relaymux_portal_onboarding_collapsed";
const MODEL_KEY = "relaymux_portal_onboarding_model";

function readStorage(key: string): string {
  try {
    return window.localStorage.getItem(key) ?? "";
  } catch {
    return "";
  }
}

function StepCard({
  index,
  title,
  description,
  done,
  doneLabel,
  todoLabel,
  children,
}: {
  index: number;
  title: string;
  description: string;
  done: boolean;
  doneLabel: string;
  todoLabel: string;
  children: ReactNode;
}) {
  return (
    <li className="flex min-w-0 flex-col justify-between gap-3 rounded-md bg-hover p-4">
      <div className="flex items-start gap-3">
        <span
          aria-hidden="true"
          className={
            done
              ? "flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-positive/20 bg-positive-bg text-positive-fg"
              : "flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-border bg-card text-[12px] font-medium text-fg-2 tabular-mono"
          }
        >
          {done ? <Check className="h-3.5 w-3.5" /> : index}
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-[14px] font-semibold text-fg">{title}</h3>
            <Badge tone={done ? "healthy" : "neutral"} className="text-[12px]">
              {done ? doneLabel : todoLabel}
            </Badge>
          </div>
          <p className="mt-1 text-[12px] text-fg-2">{description}</p>
        </div>
      </div>
      <div className="flex min-w-0 flex-col gap-2">{children}</div>
    </li>
  );
}

export function PortalOnboarding({
  activeKeys,
  models,
  overview,
  modules,
  onNavigateSection,
  onNavigateDocs,
}: {
  activeKeys: PortalApiKey[];
  models: PortalPublicModel[];
  overview: PortalOverview | null;
  modules: ConsoleConfig["portal_modules"];
  onNavigateSection: (section: "keys" | "models" | "playground") => void;
  onNavigateDocs: () => void;
}) {
  const tx = useOnboardingText();
  const [collapsed, setCollapsed] = useState<boolean>(() => readStorage(COLLAPSED_KEY) === "1");
  const [selectedModel, setSelectedModel] = useState<string>(() => readStorage(MODEL_KEY));
  const [usageConfirmed, setUsageConfirmed] = useState(false);
  const overviewHasUsage = Boolean(
    overview &&
    (overview.today_spend_micro > 0 ||
      overview.seven_day_spend_micro > 0 ||
      overview.daily_usage.some((day) => day.llm_micro > 0 || day.multimodal_micro > 0)),
  );

  useEffect(() => {
    if (!modules.usage || overviewHasUsage) return;
    let active = true;
    apiRequest<{ total?: number; summary?: { requests?: number } }>("/api/v1/portal/usage?days=30&limit=1",
    )
      .then((res) => {
        if (active && ((res.total ?? 0) > 0 || (res.summary?.requests ?? 0) > 0)) {
          setUsageConfirmed(true);
        }
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [modules.usage, overviewHasUsage]);

  useEffect(() => {
    if (models.length === 0 || !selectedModel) return;
    if (!models.some((model) => model.id === selectedModel)) {
      setSelectedModel("");
      try {
        window.localStorage.removeItem(MODEL_KEY);
      } catch {
        // Ignore storage restrictions in private browsing.
      }
    }
  }, [models, selectedModel]);

  const keyDone = activeKeys.length > 0;
  const modelDone = selectedModel !== "" && models.some((model) => model.id === selectedModel);
  const requestDone = overviewHasUsage || usageConfirmed;
  const doneCount = [keyDone, modelDone, requestDone].filter(Boolean).length;

  function toggleCollapsed() {
    setCollapsed((prev) => {
      const next = !prev;
      try {
        window.localStorage.setItem(COLLAPSED_KEY, next ? "1" : "0");
      } catch {
        // Ignore storage restrictions in private browsing.
      }
      return next;
    });
  }

  function chooseModel(id: string) {
    setSelectedModel(id);
    try {
      if (id) window.localStorage.setItem(MODEL_KEY, id);
      else window.localStorage.removeItem(MODEL_KEY);
    } catch {
      // Ignore storage restrictions in private browsing.
    }
  }

  return (
    <Panel data-testid="portal-onboarding" className="min-w-0" bodyPadding="default">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-[16px] font-semibold text-fg">{tx("onboardingTitle")}</h2>
            <Badge
              tone={doneCount === 3 ? "healthy" : "neutral"}
              className="text-[12px]"
              data-testid="portal-onboarding-progress"
            >
              {tx("onboardingProgress").replace("{done}", String(doneCount))}
            </Badge>
          </div>
          <p className="mt-1 text-[14px] text-fg-2">{tx("onboardingSubtitle")}</p>
        </div>
        <Button
          variant="ghost"
          size="sm"
          onClick={toggleCollapsed}
          aria-expanded={!collapsed}
          aria-controls="portal-onboarding-steps"
          data-testid="portal-onboarding-toggle"
        >
          {collapsed ? <ChevronDown className="h-4 w-4" /> : <ChevronUp className="h-4 w-4" />}
          <span>{collapsed ? tx("onboardingExpand") : tx("onboardingCollapse")}</span>
        </Button>
      </div>

      {!collapsed ? (
        <ol id="portal-onboarding-steps" className="mt-4 grid grid-cols-1 gap-3 lg:grid-cols-3">
          <StepCard
            index={1}
            title={tx("onboardingStep1Title")}
            description={tx("onboardingStep1Desc")}
            done={keyDone}
            doneLabel={tx("onboardingDone")}
            todoLabel={tx("onboardingTodo")}
          >
            {modules.keys ? (
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  size="sm"
                  variant={keyDone ? "secondary" : "primary"}
                  onClick={() => onNavigateSection("keys")}
                  data-testid="portal-onboarding-keys-action"
                >
                  {keyDone ? tx("onboardingViewKeys") : tx("onboardingCreateKey")}
                </Button>
              </div>
            ) : null}
          </StepCard>

          <StepCard
            index={2}
            title={tx("onboardingStep2Title")}
            description={tx("onboardingStep2Desc")}
            done={modelDone}
            doneLabel={tx("onboardingDone")}
            todoLabel={tx("onboardingTodo")}
          >
            {modules.models ? (
              <div className="flex flex-wrap items-center gap-2">
                <Select
                  value={modelDone ? selectedModel : ""}
                  onChange={(value) => chooseModel(String(value))}
                  disabled={models.length === 0}
                  aria-label={tx("onboardingSelectModel")}
                  placeholder={models.length === 0 ? tx("onboardingNoModels") : tx("onboardingSelectModel")}
                  className="min-w-0 flex-1"
                  data-testid="portal-onboarding-model-select"
                >
                  <SelectOption value="">
                    {models.length === 0 ? tx("onboardingNoModels") : tx("onboardingSelectModel")}
                  </SelectOption>
                  {models.map((model) => (
                    <SelectOption key={model.id} value={model.id}>
                      <span className="inline-flex min-w-0 items-center gap-2">
                        <ModelVendorIcon modelId={model.id} displayName={model.display_name} size="sm" />
                        <span className="truncate">{model.id}</span>
                      </span>
                    </SelectOption>
                  ))}
                </Select>
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => onNavigateSection("models")}
                  data-testid="portal-onboarding-models-action"
                >
                  {tx("onboardingBrowseModels")}
                </Button>
              </div>
            ) : null}
            {modelDone ? (
              <div className="flex min-w-0 items-center gap-1.5 truncate text-[12px] text-fg-2">
                <span>{tx("onboardingSelectedModel")}</span>
                <ModelVendorIcon modelId={selectedModel} size="sm" />
                <span className="truncate tabular-mono text-fg">{selectedModel}</span>
              </div>
            ) : null}
          </StepCard>

          <StepCard
            index={3}
            title={tx("onboardingStep3Title")}
            description={tx("onboardingStep3Desc")}
            done={requestDone}
            doneLabel={tx("onboardingDone")}
            todoLabel={tx("onboardingTodo")}
          >
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                variant={requestDone ? "secondary" : "primary"}
                onClick={
                  modules.playground ? () => onNavigateSection("playground") : onNavigateDocs
                }
                data-testid="portal-onboarding-request-action"
              >
                {modules.playground
                  ? tx("onboardingOpenPlayground")
                  : tx("onboardingOpenQuickstart")}
              </Button>
            </div>
          </StepCard>
        </ol>
      ) : null}
    </Panel>
  );
}
