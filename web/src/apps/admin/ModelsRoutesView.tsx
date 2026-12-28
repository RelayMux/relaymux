import { Plus, Search } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  Button,
  DataTable,
  EmptyState,
  Input,
  Panel,
  PriceUnitToggle,
  RadioGroup,
  RadioGroupItem,
  Select,
  SelectOption,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import type { PriceUnit } from "@/lib/catalog-pricing";
import { useReferenceMoney } from "@/lib/display-currency-context";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel, MARGIN_FILTERS } from "./adminEnums";
import { useAdminCatalogText } from "./catalogText";
import { DeriveNonThinkingModal } from "./DeriveNonThinkingModal";
import type { AdminMessageKey } from "./i18n";
import { formatRetailPricing, modelCatalogColumns } from "./modelCatalogColumns";
import { ModelFormPanel } from "./ModelFormPanel";
import { ModelPriceDetailsDrawer } from "./ModelPriceDetailsDrawer";
import { ModelRoutesInspectorDrawer } from "./ModelRoutesInspectorDrawer";
import { PriceReferenceDrawer } from "./PriceReferenceDrawer";
import { RouteFormPanel } from "./RouteFormPanel";
import type { AdminModel, AdminRouteWithProvider, ReasoningDisableProbeResult } from "./types";
import { useModelsCatalog } from "./useModelsCatalog";

const MODALITY_FILTERS: ReadonlyArray<{ value: string; key: AdminMessageKey }> = [
  { value: "All", key: "modalityAll" },
  { value: "LLM", key: "modalityLlm" },
  { value: "Image", key: "modalityImageLabel" },
  { value: "Video", key: "modalityVideoLabel" },
  { value: "Audio", key: "modalityAudioLabel" },
  { value: "Embedding", key: "modalityEmbeddingLabel" },
  { value: "Rerank", key: "modalityRerankLabel" },
];

export function ModelsRoutesView({
  ta,
  createSignal,
  onCreateHandled,
}: {
  ta: (key: AdminMessageKey) => string;
  createSignal: number;
  onCreateHandled?: () => void;
}) {
  const catalog = useModelsCatalog(ta);
  const tc = useAdminCatalogText();
  const [modelQuery, setModelQuery] = useState("");
  const [priceUnit, setPriceUnit] = useState<PriceUnit>("1m");
  const [priceDetailsId, setPriceDetailsId] = useState("");
  const [modality, setModality] = useState("All");
  const [accessFilter, setAccessFilter] = useState("all");
  const [marginFilter, setMarginFilter] = useState("all");
  const [modelDrawerOpen, setModelDrawerOpen] = useState(false);
  const [editingModel, setEditingModel] = useState<AdminModel | null>(null);
  const [routeDrawerOpen, setRouteDrawerOpen] = useState(false);
  const [editingRoute, setEditingRoute] = useState<AdminRouteWithProvider["route"] | null>(null);
  const [simulateOpen, setSimulateOpen] = useState(false);
  const [priceReferenceOpen, setPriceReferenceOpen] = useState(false);
  const [probingReasoningDisable, setProbingReasoningDisable] = useState(false);
  const [reasoningProbeResults, setReasoningProbeResults] = useState<ReasoningDisableProbeResult[] | null>(null);
  const [reasoningProbeError, setReasoningProbeError] = useState("");
  const [deriveOpen, setDeriveOpen] = useState(false);
  const handledCreateSignal = useRef(0);
  const onCreateHandledRef = useRef(onCreateHandled);
  onCreateHandledRef.current = onCreateHandled;

  useEffect(() => {
    if (createSignal <= 0) {
      handledCreateSignal.current = 0;
      return;
    }
    if (createSignal === handledCreateSignal.current) return;
    handledCreateSignal.current = createSignal;
    setEditingModel(null);
    setModelDrawerOpen(true);
    onCreateHandledRef.current?.();
  }, [createSignal]);

  const filteredModels = useMemo(() => {
    const q = modelQuery.trim().toLowerCase();
    return catalog.models.filter((m) => {
      const modMatch = modality === "All" || m.modality.toLowerCase() === modality.toLowerCase();
      const accessMatch = accessFilter === "all" || m.access_mode === accessFilter;
      const margin = m.margin_summary?.status ?? "cost_unknown";
      const marginMatch =
        marginFilter === "all" ||
        marginFilter === margin ||
        (marginFilter === "needs_setup" && (margin === "cost_unknown" || margin === "no_routes"));
      const qMatch = !q || m.id.toLowerCase().includes(q) || m.display_name.toLowerCase().includes(q);
      return modMatch && accessMatch && marginMatch && qMatch;
    });
  }, [catalog.models, modelQuery, modality, accessFilter, marginFilter]);

  const hasActiveFilters =
    modelQuery.trim() !== "" || modality !== "All" || accessFilter !== "all" || marginFilter !== "all";

  function resetFilters() {
    setModelQuery("");
    setModality("All");
    setAccessFilter("all");
    setMarginFilter("all");
  }

  function openRoutesInspector(model: AdminModel) {
    setSimulateOpen(false);
    setReasoningProbeResults(null);
    setReasoningProbeError("");
    setDeriveOpen(false);
    catalog.openRoutesInspector(model);
  }

  async function handleProbeReasoningDisable() {
    if (!catalog.activeModel || probingReasoningDisable) return;
    setProbingReasoningDisable(true);
    setReasoningProbeError("");
    setReasoningProbeResults(null);
    try {
      const res = await apiRequest<{ model_id: string; results: ReasoningDisableProbeResult[] }>(
        `/api/v1/admin/models/${encodeURIComponent(catalog.activeModel.id)}/probe-reasoning-disable`,
        { method: "POST", body: {} },
      );
      setReasoningProbeResults(res.results ?? []);
    } catch (err) {
      setReasoningProbeError(err instanceof ApiError ? err.message : tc("probeReasoningDisableFailed"));
    } finally {
      setProbingReasoningDisable(false);
    }
  }

  async function handleDerivedNonThinking(newModelId: string, failedRoutes: number) {
    setDeriveOpen(false);
    setReasoningProbeResults(null);
    setReasoningProbeError("");
    await catalog.loadCatalog();
    if (failedRoutes > 0) {
      catalog.setErrorMsg(
        tc("deriveNonThinkingPartialRoutesWarn")
          .replace("{id}", newModelId)
          .replace("{failed}", String(failedRoutes)),
      );
    } else {
      catalog.setStatusMsg(tc("deriveNonThinkingCreatedMsg").replace("{id}", newModelId));
    }
    const fresh = await apiRequest<{ data: AdminModel[] }>("/api/v1/admin/models").catch(() => null);
    const created = fresh?.data?.find((m) => m.id === newModelId);
    if (created) {
      catalog.openRoutesInspector(created);
    }
  }

  function openCreateModel() {
    catalog.setErrorMsg("");
    setEditingModel(null);
    setModelDrawerOpen(true);
  }

  function openEditModel(model: AdminModel) {
    catalog.setErrorMsg("");
    setEditingModel(model);
    setModelDrawerOpen(true);
  }

  function closeModelDrawer() {
    setModelDrawerOpen(false);
    setEditingModel(null);
  }

  function openAttachRoute() {
    if (!catalog.activeModel) return;
    catalog.setErrorMsg("");
    setEditingRoute(null);
    setRouteDrawerOpen(true);
  }

  function openEditRoute(route: AdminRouteWithProvider["route"]) {
    catalog.setErrorMsg("");
    setEditingRoute(route);
    setRouteDrawerOpen(true);
  }

  function closeRouteDrawer() {
    setRouteDrawerOpen(false);
    setEditingRoute(null);
  }

  async function handleModelSaved(id: string) {
    closeModelDrawer();
    await catalog.handleModelSaved(id);
  }

  async function handleRouteSaved() {
    closeRouteDrawer();
    await catalog.handleRouteSaved();
  }

  async function handleDeleteModel(id: string) {
    const deleted = await catalog.handleDeleteModel(id);
    if (deleted) {
      closeModelDrawer();
      closeRouteDrawer();
    }
  }

  const referenceMoney = useReferenceMoney();
  const modelColumns = modelCatalogColumns(
    ta,
    catalog.currency,
    priceUnit,
    setPriceDetailsId,
    openRoutesInspector,
    openEditModel,
    handleDeleteModel,
  );
  const priceDetails = catalog.models.find((model) => model.id === priceDetailsId);
  const activeRetailSummary = catalog.activeModel
    ? formatRetailPricing(catalog.activeModel, catalog.currency, ta, referenceMoney)
    : "";

  return (
    <div className="w-full min-w-0 space-y-6 px-6 pt-3 pb-6">
      <AdminPageHeader
        section="models"
        actions={
          <>
            <Button variant="secondary" onClick={() => setPriceReferenceOpen(true)}>
              {ta("priceReferenceTitle")}
            </Button>
            <Button variant="primary" data-testid="create-model" onClick={openCreateModel}>
              <Plus className="h-3.5 w-3.5" />
              <span>{ta("addModel")}</span>
            </Button>
          </>
        }
      />
      {priceReferenceOpen ? (
        <PriceReferenceDrawer
          onClose={() => setPriceReferenceOpen(false)}
          onCatalogChanged={() => catalog.loadCatalog()}
          baseCurrency={catalog.currency}
          fxRatePPM={catalog.fxRatePPM}
          ta={ta}
        />
      ) : null}

      {catalog.statusMsg ? (
        <div className="rounded-md bg-positive-bg px-3 py-2 text-[13px] text-positive-fg">{catalog.statusMsg}</div>
      ) : null}
      {catalog.errorMsg ? (
        <div role="alert" className="rounded-md bg-negative-bg px-3 py-2 text-[13px] text-negative-fg">
          {catalog.errorMsg}
        </div>
      ) : null}

      {catalog.models.length === 0 ? (
        <Panel bodyPadding="default">
          <EmptyState
            title={ta("modelsEmptyTitle")}
            description={ta("modelsEmptyDesc")}
            action={
              <Button variant="primary" onClick={openCreateModel}>
                <Plus className="h-3.5 w-3.5" />
                <span>{ta("addModel")}</span>
              </Button>
            }
          />
        </Panel>
      ) : (
        <Panel bodyPadding="default" className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <RadioGroup
              orientation="horizontal"
              aria-label={ta("modalityLabel")}
              value={modality}
              onValueChange={setModality}
              className="flex-row flex-wrap gap-0.5 rounded-lg border border-border bg-bg p-0.5"
            >
              {MODALITY_FILTERS.map((opt) => (
                <RadioGroupItem key={opt.value} value={opt.value} variant="segmented">
                  {ta(opt.key)}
                </RadioGroupItem>
              ))}
            </RadioGroup>

            <div className="flex flex-wrap items-center gap-2">
              <PriceUnitToggle unit={priceUnit} onChange={setPriceUnit} label={ta("modelPriceUnit")} testId="admin-model-price-unit" />
              <Input
                id="models-filter-query"
                value={modelQuery}
                onChange={(e) => setModelQuery(e.target.value)}
                placeholder={ta("modelsFilterPlaceholder")}
                leadingIcon={<Search className="h-3.5 w-3.5" />}
                containerClassName="w-[220px]"
              />
              <Select id="models-filter-access" value={accessFilter} onChange={setAccessFilter} className="w-[150px]">
                <SelectOption value="all">{ta("modalityAll")}</SelectOption>
                <SelectOption value="public">{adminEnumLabel(ta, "public")}</SelectOption>
                <SelectOption value="whitelist_only">{adminEnumLabel(ta, "whitelist_only")}</SelectOption>
              </Select>
              <Select
                id="models-filter-margin"
                aria-label={ta("marginStatusFilter")}
                value={marginFilter}
                onChange={setMarginFilter}
                className="w-[170px]"
              >
                {MARGIN_FILTERS.map(({ value, key }) => (
                  <SelectOption key={value} value={value}>
                    {value === "all" ? ta("marginStatusFilter") : ta(key)}
                  </SelectOption>
                ))}
              </Select>
              <span className="text-[12px] text-fg-2 tabular-mono">
                {ta("catalogModelCount").replace("{count}", String(filteredModels.length))}
              </span>
            </div>
          </div>

          <DataTable
            className="lg:[&_table]:min-w-0 lg:[&_table]:table-fixed lg:[&_td]:px-2 lg:[&_th]:px-2"
            columns={modelColumns}
            rows={filteredModels}
            rowKey={(r) => r.id}
            selectedKey={catalog.inspectorOpen ? catalog.selectedModelId : undefined}
            onRowSelect={openRoutesInspector}
            emptyMessage={ta("modelsEmptyFilter")}
            framed={false}
            hasActiveFilters={hasActiveFilters}
            onResetFilters={hasActiveFilters ? resetFilters : undefined}
            pageSizeOptions={[20, 50, 100]}
          />
        </Panel>
      )}

      {priceDetails ? (
        <ModelPriceDetailsDrawer
          key={priceDetails.id}
          model={priceDetails}
          baseCurrency={catalog.currency}
          unit={priceUnit}
          setUnit={setPriceUnit}
          onClose={() => setPriceDetailsId("")}
          ta={ta}
        />
      ) : null}

      <ModelRoutesInspectorDrawer
        open={catalog.inspectorOpen}
        activeModel={catalog.activeModel}
        activeRetailSummary={activeRetailSummary}
        currency={catalog.currency}
        routes={catalog.routes}
        margins={catalog.margins}
        pendingRouteIds={catalog.pendingRouteIds}
        probingRoutes={catalog.probingRoutes}
        probingReasoningDisable={probingReasoningDisable}
        reasoningProbeResults={reasoningProbeResults}
        reasoningProbeError={reasoningProbeError}
        simulateOpen={simulateOpen}
        routeToggleError={catalog.routeToggleError}
        ta={ta}
        onClose={() => {
          catalog.closeInspector();
          setSimulateOpen(false);
          setReasoningProbeResults(null);
          setReasoningProbeError("");
          setDeriveOpen(false);
        }}
        onProbeRoutes={() => void catalog.handleProbeRoutes()}
        onProbeReasoningDisable={() => void handleProbeReasoningDisable()}
        onDismissReasoningProbe={() => {
          setReasoningProbeResults(null);
          setReasoningProbeError("");
        }}
        onOpenDeriveNonThinking={() => setDeriveOpen(true)}
        onToggleSimulate={() => setSimulateOpen((open) => !open)}
        onCloseSimulate={() => setSimulateOpen(false)}
        onEditModel={openEditModel}
        onAttachRoute={openAttachRoute}
        onToggleRoute={(route, enabled) => void catalog.handleToggleRoute(route, enabled)}
        onEditRoute={openEditRoute}
        onDeleteRoute={(routeId) => void catalog.handleDeleteRoute(routeId)}
      />

      {deriveOpen && catalog.activeModel ? (
        <DeriveNonThinkingModal
          source={catalog.activeModel}
          routes={catalog.routes}
          ta={ta}
          onClose={() => setDeriveOpen(false)}
          onDerived={handleDerivedNonThinking}
        />
      ) : null}

      <ModelFormPanel
        open={modelDrawerOpen}
        initial={editingModel}
        currency={catalog.currency}
        fxRatePPM={catalog.fxRatePPM}
        onSaved={handleModelSaved}
        onClose={closeModelDrawer}
      />
      {catalog.activeModel ? (
        <RouteFormPanel
          open={routeDrawerOpen}
          model={catalog.activeModel}
          baseCurrency={catalog.currency}
          fxRatePPM={catalog.fxRatePPM}
          marginFloorBPS={catalog.marginFloorBPS}
          providers={catalog.providers}
          defaultProviderId={catalog.providers[0]?.id ?? ""}
          editing={editingRoute}
          onSaved={handleRouteSaved}
          onClose={closeRouteDrawer}
        />
      ) : null}
    </div>
  );
}
