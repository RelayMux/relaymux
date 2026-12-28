import { Activity, BrainCircuit, Calculator, CopyPlus, Plus } from "lucide-react";
import { Button, Drawer } from "@/components/ui";
import { useAdminCatalogText } from "./catalogText";
import type { AdminMessageKey } from "./i18n";
import { isModelReasoningDisabled } from "./modelReasoningForm";
import { ModelRouteInspectorHeader } from "./ModelRouteInspectorHeader";
import { ModelRoutesTable } from "./ModelRoutesTable";
import { PriceSimulatorPanel } from "./PriceSimulatorPanel";
import { ReasoningDisableProbePanel } from "./ReasoningDisableProbePanel";
import { ReferencePlanEditor } from "./ReferencePlanEditor";
import type { AdminModel, AdminRouteWithProvider, ReasoningDisableProbeResult, RouteMarginInfo } from "./types";

export function ModelRoutesInspectorDrawer({
  open,
  activeModel,
  activeRetailSummary,
  currency,
  routes,
  margins,
  pendingRouteIds,
  probingRoutes,
  probingReasoningDisable,
  reasoningProbeResults,
  reasoningProbeError,
  simulateOpen,
  routeToggleError,
  ta,
  onClose,
  onProbeRoutes,
  onProbeReasoningDisable,
  onDismissReasoningProbe,
  onOpenDeriveNonThinking,
  onToggleSimulate,
  onCloseSimulate,
  onEditModel,
  onAttachRoute,
  onToggleRoute,
  onEditRoute,
  onDeleteRoute,
}: {
  open: boolean;
  activeModel: AdminModel | null;
  activeRetailSummary: string;
  currency: string;
  routes: AdminRouteWithProvider[];
  margins: Record<string, RouteMarginInfo>;
  pendingRouteIds: ReadonlySet<string>;
  probingRoutes: boolean;
  probingReasoningDisable: boolean;
  reasoningProbeResults: ReasoningDisableProbeResult[] | null;
  reasoningProbeError: string;
  simulateOpen: boolean;
  routeToggleError: string;
  ta: (key: AdminMessageKey) => string;
  onClose: () => void;
  onProbeRoutes: () => void;
  onProbeReasoningDisable: () => void;
  onDismissReasoningProbe: () => void;
  onOpenDeriveNonThinking: () => void;
  onToggleSimulate: () => void;
  onCloseSimulate: () => void;
  onEditModel: (model: AdminModel) => void;
  onAttachRoute: () => void;
  onToggleRoute: (route: AdminRouteWithProvider["route"], enabled: boolean) => void;
  onEditRoute: (route: AdminRouteWithProvider["route"]) => void;
  onDeleteRoute: (routeId: string) => void;
}) {
  const tc = useAdminCatalogText();
  const isLLM = activeModel?.modality === "llm";
  const canDeriveNonThinking = Boolean(isLLM && activeModel && !isModelReasoningDisabled(activeModel.capabilities_json));
  return (
    <Drawer
      open={open && Boolean(activeModel)}
      width={920}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      title={activeModel?.id ?? ""}
      subtitle={
        activeModel
          ? `${activeRetailSummary} · ${currency || ta("currencyUnset")} · ${ta("revLabel").replace("{rev}", String(activeModel.retail_revision))}`
          : undefined
      }
      footer={
        activeModel ? (
          <div className="flex w-full flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant="secondary"
                size="default"
                data-testid="probe-batch"
                loading={probingRoutes}
                disabled={probingRoutes}
                onClick={onProbeRoutes}
              >
                <Activity className="h-3.5 w-3.5" />
                <span>{ta("testRouteProbe")}</span>
              </Button>
              {isLLM && routes.length > 0 ? (
                <Button
                  type="button"
                  variant="secondary"
                  size="default"
                  data-testid="probe-reasoning-disable"
                  loading={probingReasoningDisable}
                  disabled={probingReasoningDisable}
                  onClick={onProbeReasoningDisable}
                >
                  <BrainCircuit className="h-3.5 w-3.5" />
                  <span>{tc("probeReasoningDisableBtn")}</span>
                </Button>
              ) : null}
              {canDeriveNonThinking ? (
                <Button
                  type="button"
                  variant="secondary"
                  size="default"
                  data-testid="derive-non-thinking"
                  onClick={onOpenDeriveNonThinking}
                >
                  <CopyPlus className="h-3.5 w-3.5" />
                  <span>{tc("deriveNonThinkingBtn")}</span>
                </Button>
              ) : null}
              <Button
                type="button"
                variant="secondary"
                size="default"
                onClick={onToggleSimulate}
                data-testid="open-simulator-btn"
              >
                <Calculator className="h-3.5 w-3.5" />
                <span>{ta("simulatePricing")}</span>
              </Button>
              <Button
                type="button"
                variant="secondary"
                size="default"
                onClick={() => onEditModel(activeModel)}
              >
                {ta("editRetailPricing")}
              </Button>
            </div>
            <Button
              type="button"
              variant="primary"
              size="default"
              data-testid="create-route"
              onClick={(event) => {
                // WebKit can activate a button without focusing it. Preserve the drawer opener.
                event.currentTarget.focus({ preventScroll: true });
                onAttachRoute();
              }}
            >
              <Plus className="h-3.5 w-3.5" />
              <span>{ta("attachRoute")}</span>
            </Button>
          </div>
        ) : null
      }
    >
      {activeModel ? (
        <div className="space-y-4">
          <ModelRouteInspectorHeader
            model={activeModel}
            routeCount={routes.length}
            retailSummary={activeRetailSummary}
            currency={currency}
            ta={ta}
          />

          {simulateOpen ? (
            <PriceSimulatorPanel
              key={activeModel.id}
              modelId={activeModel.id}
              modality={activeModel.modality}
              onClose={onCloseSimulate}
            />
          ) : null}

          <ReferencePlanEditor key={activeModel.id} modelID={activeModel.id} modality={activeModel.modality} routes={routes} />
          <ReasoningDisableProbePanel
            results={reasoningProbeResults}
            error={reasoningProbeError}
            ta={ta}
            onDismiss={onDismissReasoningProbe}
          />
          <section className="space-y-2.5">
            {routeToggleError ? (
              <div role="alert" className="rounded-md bg-negative-bg px-3 py-2 text-[13px] text-negative-fg">
                {routeToggleError}
              </div>
            ) : null}
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h3 className="text-[14px] font-semibold text-fg">
                {ta("modelsMetricAttachedRoutes")}
              </h3>
              <span className="text-[12px] text-fg-2">
                {ta("recordsCount").replace("{count}", String(routes.length))}
              </span>
            </div>
            <div className="rounded-xl border border-border bg-card">
              <ModelRoutesTable
                ta={ta}
                routes={routes}
                margins={margins}
                pendingRouteIds={pendingRouteIds}
                onToggleRoute={onToggleRoute}
                onEditRoute={onEditRoute}
                onDeleteRoute={onDeleteRoute}
              />
            </div>
          </section>
        </div>
      ) : null}
    </Drawer>
  );
}
