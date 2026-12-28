import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError, apiRequest } from "@/lib/api";
import type { AdminMessageKey } from "./i18n";
import type {
  AdminModel,
  AdminProvider,
  AdminRouteWithProvider,
  ProbeResult,
  RouteMarginInfo,
} from "./types";

export function useModelsCatalog(ta: (key: AdminMessageKey) => string) {
  const [models, setModels] = useState<AdminModel[]>([]);
  const [providers, setProviders] = useState<AdminProvider[]>([]);
  const [currency, setCurrency] = useState("");
  const [fxRatePPM, setFxRatePPM] = useState(0);
  const [marginFloorBPS, setMarginFloorBPS] = useState(0);
  const [selectedModelId, setSelectedModelId] = useState("");
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [routes, setRoutes] = useState<AdminRouteWithProvider[]>([]);
  const [margins, setMargins] = useState<Record<string, RouteMarginInfo>>({});
  const [probingRoutes, setProbingRoutes] = useState(false);
  const [statusMsg, setStatusMsg] = useState("");
  const [errorMsg, setErrorMsg] = useState("");
  const [routeToggleError, setRouteToggleError] = useState("");
  const [pendingRouteIds, setPendingRouteIds] = useState<ReadonlySet<string>>(new Set());

  const pendingRoutes = useRef(new Set<string>());
  const inspectedModelId = useRef("");
  const catalogLoadSequence = useRef(0);
  const routeLoadSequence = useRef(0);

  const loadCatalog = useCallback(async () => {
    const sequence = ++catalogLoadSequence.current;
    const [mRes, pRes, sRes] = await Promise.all([
      apiRequest<{ data: AdminModel[] }>("/api/v1/admin/models"),
      apiRequest<{ data: AdminProvider[] }>("/api/v1/admin/providers"),
      apiRequest<{ settings: { base_currency: string; margin_floor_bps: number }; usd_cny?: { rate_ppm: number } }>(
        "/api/v1/admin/settings",
      ),
    ]);
    if (catalogLoadSequence.current !== sequence) return;
    const list = mRes.data ?? [];
    setModels(list);
    setProviders(pRes.data ?? []);
    setCurrency(sRes.settings?.base_currency || "");
    setMarginFloorBPS(sRes.settings?.margin_floor_bps ?? 0);
    setFxRatePPM(sRes.usd_cny?.rate_ppm ?? 0);
    setSelectedModelId((prev) => (prev && list.some((m) => m.id === prev) ? prev : ""));
  }, []);

  const loadRoutes = useCallback(async (modelId: string) => {
    if (inspectedModelId.current !== modelId) return;
    const sequence = ++routeLoadSequence.current;
    const path = `/api/v1/admin/models/${encodeURIComponent(modelId)}`;
    const isCurrent = () => inspectedModelId.current === modelId && routeLoadSequence.current === sequence;
    const results = await Promise.allSettled([
      apiRequest<{ data: AdminRouteWithProvider[] }>(`${path}/routes`).then(({ data }) => {
        if (isCurrent()) setRoutes(data ?? []);
      }),
      apiRequest<{ routes?: RouteMarginInfo[] }>(`${path}/margin`).then(({ routes: marginList }) => {
        if (isCurrent()) setMargins(Object.fromEntries((marginList ?? []).map((info) => [info.route_id, info])));
      }),
    ]);
    for (const result of results) {
      if (result.status === "rejected") throw result.reason;
    }
  }, []);

  useEffect(() => {
    void loadCatalog();
  }, [loadCatalog]);

  useEffect(() => {
    if (inspectorOpen && selectedModelId) {
      void loadRoutes(selectedModelId).catch(() => {
        if (inspectedModelId.current === selectedModelId) setRouteToggleError(ta("catalogMarginRefreshFailed"));
      });
    } else if (!selectedModelId) {
      setRoutes([]);
      setMargins({});
    }
  }, [inspectorOpen, selectedModelId, loadRoutes, ta]);

  const activeModel = models.find((m) => m.id === selectedModelId) ?? null;

  function openRoutesInspector(model: AdminModel) {
    setErrorMsg("");
    setRouteToggleError("");
    if (inspectedModelId.current !== model.id) {
      setRoutes([]);
      setMargins({});
      inspectedModelId.current = model.id;
    }
    setSelectedModelId(model.id);
    setInspectorOpen(true);
  }

  function closeInspector() {
    setInspectorOpen(false);
  }

  async function handleModelSaved(id: string) {
    setStatusMsg(ta("modelSavedMsg").replace("{id}", id));
    await loadCatalog();
    if (inspectorOpen && selectedModelId === id) {
      await loadRoutes(id);
    }
  }

  async function handleRouteSaved() {
    const activeId = activeModel?.id;
    setStatusMsg(ta("routeSavedMsg"));
    try {
      await Promise.all([loadCatalog(), activeId && loadRoutes(activeId)]);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : ta("catalogMarginRefreshFailed"));
    }
  }

  async function handleToggleRoute(route: AdminRouteWithProvider["route"], enabled: boolean) {
    const pending = pendingRoutes.current;
    if (pending.has(route.id)) return;
    pending.add(route.id);
    setPendingRouteIds(new Set(pending));
    setRouteToggleError("");

    try {
      let error = "";
      try {
        const saved = await apiRequest<typeof route>(`/api/v1/admin/routes/${encodeURIComponent(route.id)}/enabled`, {
          method: "PATCH",
          body: { enabled, cost_revision: route.cost_revision },
        });
        setRoutes((current) =>
          current.map((row) =>
            row.route.id === saved.id && row.route.cost_revision < saved.cost_revision
              ? { ...row, route: saved }
              : row,
          ),
        );
      } catch (err) {
        error =
          err instanceof ApiError && err.status === 409 && err.code === "conflict"
            ? ta("routeToggleConflict")
            : [ta("routeToggleFailed"), err instanceof ApiError ? err.message : ""].filter(Boolean).join(" ");
        if (inspectedModelId.current === route.model_id) setRouteToggleError(error);
      }
      const refreshed = await Promise.allSettled([loadCatalog(), loadRoutes(route.model_id)]);
      if (inspectedModelId.current === route.model_id && refreshed.some((result) => result.status === "rejected")) {
        setRouteToggleError([error, ta("catalogMarginRefreshFailed")].filter(Boolean).join(" "));
      }
    } finally {
      pending.delete(route.id);
      setPendingRouteIds(new Set(pending));
    }
  }

  async function handleDeleteModel(id: string) {
    setErrorMsg("");
    setStatusMsg("");
    try {
      await apiRequest(`/api/v1/admin/models/${encodeURIComponent(id)}`, { method: "DELETE" });
      setStatusMsg(ta("modelsDeletedMsg").replace("{id}", id));
      if (selectedModelId === id) {
        setInspectorOpen(false);
        setSelectedModelId("");
      }
      await loadCatalog();
      return true;
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : ta("modelDeleteFailed"));
      return false;
    }
  }

  async function handleDeleteRoute(routeId: string) {
    if (!activeModel) return;
    setErrorMsg("");
    try {
      await apiRequest(`/api/v1/admin/routes/${routeId}`, { method: "DELETE" });
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : ta("routeDeleteFailed"));
      return;
    }
    try {
      await Promise.all([loadCatalog(), loadRoutes(activeModel.id)]);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : ta("catalogMarginRefreshFailed"));
    }
  }

  async function handleProbeRoutes() {
    if (probingRoutes) return;
    setErrorMsg("");
    setStatusMsg("");
    const uniqueProvIds = [...new Set(routes.map((r) => r.provider.id))];
    if (uniqueProvIds.length === 0) {
      setStatusMsg(ta("routeProbeEmpty"));
      return;
    }
    setProbingRoutes(true);
    try {
      await apiRequest<{ results: Record<string, ProbeResult> }>("/api/v1/admin/providers/probe-batch", {
        method: "POST",
        body: { provider_ids: uniqueProvIds },
      });
      setStatusMsg(ta("routeProbeDone").replace("{count}", String(uniqueProvIds.length)));
      if (activeModel) await loadRoutes(activeModel.id);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : ta("probeActionFailed"));
    } finally {
      setProbingRoutes(false);
    }
  }

  return {
    models,
    providers,
    currency,
    fxRatePPM,
    marginFloorBPS,
    selectedModelId,
    activeModel,
    inspectorOpen,
    routes,
    margins,
    probingRoutes,
    statusMsg,
    errorMsg,
    routeToggleError,
    pendingRouteIds,
    setStatusMsg,
    setErrorMsg,
    loadCatalog,
    openRoutesInspector,
    closeInspector,
    handleModelSaved,
    handleRouteSaved,
    handleToggleRoute,
    handleDeleteModel,
    handleDeleteRoute,
    handleProbeRoutes,
  };
}
