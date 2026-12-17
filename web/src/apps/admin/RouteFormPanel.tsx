import { type FormEvent, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminCatalogText } from "./catalogText";
import { useAdminText } from "./i18n";
import type { AdminProvider, AdminRouteWithProvider } from "./types";

const DEFAULT_COST_SPEC =
  '{"v":1,"currency":"CNY","items":[{"meter":"input_tokens","basis":1000000,"tiers":[{"price_micro":5000000}]},{"meter":"output_tokens","basis":1000000,"tiers":[{"price_micro":20000000}]}]}';

type CostBuilderMode = "token" | "fixed" | "monthly";

export function RouteFormPanel({
  open,
  modelId,
  providers,
  defaultProviderId,
  editing,
  onSaved,
  onClose,
}: {
  open: boolean;
  modelId: string;
  providers: AdminProvider[];
  defaultProviderId: string;
  editing: AdminRouteWithProvider["route"] | null;
  onSaved: () => Promise<void>;
  onClose: () => void;
}) {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const busyRef = useRef(false);
  const [providerId, setProviderId] = useState("");
  const [upstreamModel, setUpstreamModel] = useState("");
  const [priority, setPriority] = useState("10");
  const [weight, setWeight] = useState("100");
  const [zone, setZone] = useState("");
  const [pluginId, setPluginId] = useState("");
  const [pluginConfig, setPluginConfig] = useState("{}");
  const [costSpec, setCostSpec] = useState(DEFAULT_COST_SPEC);
  const [allowLossy, setAllowLossy] = useState(false);
  const [enabled, setEnabled] = useState(true);
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  // Structured procurement cost builder (keeps raw JSON editable for advanced tiered specs).
  const [builderMode, setBuilderMode] = useState<CostBuilderMode>("token");
  const [builderCurrency, setBuilderCurrency] = useState<"CNY" | "USD">("CNY");
  const [inputPrice, setInputPrice] = useState("5");
  const [outputPrice, setOutputPrice] = useState("20");
  const [fixedPrice, setFixedPrice] = useState("1");
  const [monthlyFee, setMonthlyFee] = useState("4800");
  const [builderMsg, setBuilderMsg] = useState("");

  useEffect(() => {
    setErrMsg("");
    setBuilderMsg("");
    if (!open) return;
    if (editing) {
      setProviderId(editing.provider_id);
      setUpstreamModel(editing.upstream_model);
      setPriority(String(editing.priority));
      setWeight(String(editing.weight));
      setZone(editing.zone ?? "");
      setPluginId(editing.plugin_id ?? "");
      setPluginConfig(editing.plugin_config_json || "{}");
      setCostSpec(editing.cost_spec_json || DEFAULT_COST_SPEC);
      setAllowLossy(editing.allow_lossy_failover ?? false);
      setEnabled(editing.enabled ?? true);
    } else {
      setProviderId(defaultProviderId);
      setUpstreamModel("");
      setPriority("10");
      setWeight("100");
      setZone("");
      setPluginId("");
      setPluginConfig("{}");
      setCostSpec(DEFAULT_COST_SPEC);
      setAllowLossy(false);
      setEnabled(true);
    }
    setBuilderMode("token");
    setBuilderCurrency("CNY");
    setInputPrice("5");
    setOutputPrice("20");
    setFixedPrice("1");
    setMonthlyFee("4800");
  }, [open, editing, defaultProviderId]);

  function applyBuilder() {
    setErrMsg("");
    setBuilderMsg("");
    const toMicro = (raw: string) => Math.round(Number(raw) * 1_000_000);
    const rawValues =
      builderMode === "token"
        ? [inputPrice, outputPrice]
        : builderMode === "fixed"
          ? [fixedPrice]
          : [monthlyFee];
    if (rawValues.some((v) => v.trim() === "" || !Number.isFinite(Number(v)) || Number(v) < 0)) {
      setErrMsg(ta("routeBuilderInvalid"));
      return;
    }
    let spec: Record<string, unknown>;
    if (builderMode === "monthly") {
      spec = { v: 1, currency: builderCurrency, monthly_fee_micro: toMicro(monthlyFee) };
    } else if (builderMode === "fixed") {
      spec = {
        v: 1,
        currency: builderCurrency,
        items: [{ meter: "calls", basis: 1, tiers: [{ price_micro: toMicro(fixedPrice) }] }],
      };
    } else {
      spec = {
        v: 1,
        currency: builderCurrency,
        items: [
          { meter: "input_tokens", basis: 1_000_000, tiers: [{ price_micro: toMicro(inputPrice) }] },
          { meter: "output_tokens", basis: 1_000_000, tiers: [{ price_micro: toMicro(outputPrice) }] },
        ],
      };
    }
    setCostSpec(JSON.stringify(spec));
    setBuilderMsg(ta("routeBuilderApplied"));
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (busyRef.current) return;
    setErrMsg("");
    busyRef.current = true;
    setBusy(true);
    try {
      if (editing) {
        await apiRequest(`/api/v1/admin/routes/${editing.id}`, {
          method: "PUT",
          body: {
            cost_revision: editing.cost_revision,
            upstream_model: upstreamModel.trim(),
            priority: Number(priority || 10),
            weight: Number(weight || 100),
            zone: zone.trim(),
            plugin_id: pluginId.trim(),
            plugin_config_json: pluginConfig.trim() || "{}",
            cost_spec_json: costSpec.trim(),
            allow_lossy_failover: allowLossy,
            enabled,
          },
        });
      } else {
        await apiRequest(`/api/v1/admin/models/${encodeURIComponent(modelId)}/routes`, {
          method: "POST",
          body: {
            provider_id: providerId,
            upstream_model: upstreamModel.trim(),
            priority: Number(priority || 10),
            weight: Number(weight || 100),
            zone: zone.trim(),
            plugin_id: pluginId.trim(),
            plugin_config_json: pluginConfig.trim() || "{}",
            cost_spec_json: costSpec.trim(),
            allow_lossy_failover: allowLossy,
            enabled,
          },
        });
      }
      await onSaved();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? `${err.code}: ${err.message}` : ta("routeSaveFailed"));
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      title={
        editing
          ? ta("routeEditTitle").replace("{id}", editing.id).replace("{rev}", String(editing.cost_revision))
          : ta("routeAttachTitle").replace("{model}", modelId)
      }
      subtitle={tc("catalogRouteFormSubtitle")}
      className="max-w-[680px]"
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
            {ta("cancel")}
          </Button>
          <Button type="submit" form="route-form" variant="primary" loading={busy} disabled={busy}>
            {editing ? ta("routeUpdateBtn") : ta("routePublishBtn")}
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div role="alert" className="mb-3 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}
      <form id="route-form" onSubmit={handleSubmit} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        {!editing ? (
          <div className="flex flex-col gap-1.5 sm:col-span-2">
            <label htmlFor="route-provider" className="text-[12px] font-medium text-secondary">{ta("providerLabel")}</label>
            <select
              id="route-provider"
              value={providerId}
              onChange={(e) => setProviderId(e.target.value)}
              className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
              required
            >
              {providers.map((p) => (
                <option key={p.id} value={p.id}>{p.name}</option>
              ))}
            </select>
          </div>
        ) : null}
        <Input
          id="route-upstream-model"
          label={ta("colUpstreamModel")}
          value={upstreamModel}
          onChange={(e) => setUpstreamModel(e.target.value)}
          placeholder="claude-sonnet-4-6"
          required
          className="tabular-mono"
        />
        <Input
          id="route-zone"
          label={ta("colZone")}
          value={zone}
          onChange={(e) => setZone(e.target.value)}
          placeholder={tc("catalogRouteZonePlaceholder")}
        />
        <Input
          id="route-priority"
          label={ta("colPriority")}
          type="number"
          value={priority}
          onChange={(e) => setPriority(e.target.value)}
          className="tabular-mono"
        />
        <Input
          id="route-weight"
          label={ta("colWeight")}
          type="number"
          value={weight}
          onChange={(e) => setWeight(e.target.value)}
          className="tabular-mono"
        />
        <Input
          id="route-plugin-id"
          label={ta("pluginIdMultimodal")}
          value={pluginId}
          onChange={(e) => setPluginId(e.target.value)}
          placeholder="fal-video / openai-images"
          className="tabular-mono"
        />
        <Input
          id="route-plugin-config"
          label={ta("pluginConfigLabel")}
          value={pluginConfig}
          onChange={(e) => setPluginConfig(e.target.value)}
          placeholder="{}"
          className="tabular-mono"
        />
        <div className="flex flex-wrap items-center gap-4 text-[14px] text-secondary sm:col-span-2">
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={allowLossy} onChange={(e) => setAllowLossy(e.target.checked)} />
            <span>{tc("catalogRouteAllowLossy")}</span>
          </label>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
            <span>{ta("enabledLabel")}</span>
          </label>
        </div>

        <div className="rounded-control border border-hairline bg-canvas p-4 sm:col-span-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-[14px] font-medium text-primary">{ta("routeBuilderTitle")}</span>
            <span className="text-[12px] text-tertiary">{ta("routeBuilderHint")}</span>
          </div>
          <div className="mt-2 grid grid-cols-1 gap-2 sm:grid-cols-2 md:grid-cols-3">
            <div className="flex flex-col gap-1.5">
              <label htmlFor="cost-builder-mode" className="text-[12px] font-medium text-secondary">{ta("routeBuilderMode")}</label>
              <select
                id="cost-builder-mode"
                value={builderMode}
                onChange={(e) => setBuilderMode(e.target.value as CostBuilderMode)}
                className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
              >
                <option value="token">{ta("routeModeToken")}</option>
                <option value="fixed">{ta("routeModeFixed")}</option>
                <option value="monthly">{ta("routeModeMonthly")}</option>
              </select>
            </div>
            <div className="flex flex-col gap-1.5">
              <label htmlFor="cost-builder-currency" className="text-[12px] font-medium text-secondary">{ta("currencyLabel")}</label>
              <select
                id="cost-builder-currency"
                value={builderCurrency}
                onChange={(e) => setBuilderCurrency(e.target.value as "CNY" | "USD")}
                className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
              >
                <option value="CNY">CNY</option>
                <option value="USD">USD</option>
              </select>
            </div>
            {builderMode === "token" ? (
              <>
                <Input
                  id="cost-builder-input"
                  label={ta("inputPriceLabel").replace("{cur}", builderCurrency)}
                  value={inputPrice}
                  onChange={(e) => setInputPrice(e.target.value)}
                  className="tabular-mono"
                />
                <Input
                  id="cost-builder-output"
                  label={ta("outputPriceLabel").replace("{cur}", builderCurrency)}
                  value={outputPrice}
                  onChange={(e) => setOutputPrice(e.target.value)}
                  className="tabular-mono"
                />
              </>
            ) : builderMode === "fixed" ? (
              <Input
                id="cost-builder-fixed"
                label={ta("routeFixedPerCall").replace("{cur}", builderCurrency)}
                value={fixedPrice}
                onChange={(e) => setFixedPrice(e.target.value)}
                className="tabular-mono"
              />
            ) : (
              <Input
                id="cost-builder-monthly"
                label={`${ta("analyticsMonthlyFee")} (${builderCurrency})`}
                value={monthlyFee}
                onChange={(e) => setMonthlyFee(e.target.value)}
                className="tabular-mono"
              />
            )}
            <div className="flex items-end">
              <Button type="button" size="sm" variant="secondary" data-testid="apply-cost-builder-btn" onClick={applyBuilder}>
                {ta("routeBuilderApply")}
              </Button>
            </div>
          </div>
          {builderMsg ? <div className="mt-2 text-[12px] text-healthy">{builderMsg}</div> : null}
        </div>

        <div className="flex flex-col gap-1.5 sm:col-span-2">
          <label htmlFor="route-cost-spec" className="text-[12px] font-medium text-secondary">{ta("routeCostSpecLabel")}</label>
          <textarea
            id="route-cost-spec"
            rows={3}
            value={costSpec}
            onChange={(e) => setCostSpec(e.target.value)}
            className="rounded-control border border-hairline bg-panel p-2.5 text-[14px] text-primary tabular-mono"
            required
          />
        </div>
      </form>
    </Drawer>
  );
}
