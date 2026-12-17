import { type FormEvent, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption, TextArea } from "@/components/ui/form-controls";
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

  const routeCanSubmit = Boolean(editing) || providers.some((p) => p.id === providerId);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (!routeCanSubmit) {
      setErrMsg(providers.length === 0 ? ta("providersEmpty") : "");
      return;
    }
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
          <Button
            type="submit"
            form="route-form"
            variant="primary"
            loading={busy}
            disabled={busy || !routeCanSubmit}
          >
            {editing ? ta("routeUpdateBtn") : ta("routePublishBtn")}
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div role="alert" className="mb-3 rounded-arco-medium bg-arco-danger-light-1 px-3 py-1.5 text-[12px] text-arco-danger-6">
          {errMsg}
        </div>
      ) : null}
      <form id="route-form" onSubmit={handleSubmit} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        {!editing ? (
          <div className="sm:col-span-2">
            <Select
              id="route-provider"
              label={ta("providerLabel")}
              value={providerId}
              onChange={setProviderId}
              placeholder={ta("providerLabel")}
              aria-invalid={!routeCanSubmit ? true : undefined}
              required
            >
              {providers.map((p) => (
                <SelectOption key={p.id} value={p.id}>
                  {p.name}
                </SelectOption>
              ))}
            </Select>
            {!editing && providers.length === 0 ? (
              <p className="mt-1 text-[12px] text-arco-warning-6">{ta("providersEmpty")}</p>
            ) : null}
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
        <div className="flex flex-wrap items-center gap-x-6 gap-y-3 border-t border-arco-border-2 pt-3 sm:col-span-2">
          <Checkbox checked={allowLossy} onChange={(e) => setAllowLossy(e.target.checked)}>
            {tc("catalogRouteAllowLossy")}
          </Checkbox>
          <Checkbox checked={enabled} onChange={(e) => setEnabled(e.target.checked)}>
            {ta("enabledLabel")}
          </Checkbox>
        </div>

        <div className="rounded-arco-medium bg-arco-fill-1 p-4 sm:col-span-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-[14px] font-medium text-arco-text-1">{ta("routeBuilderTitle")}</span>
            <span className="text-[12px] text-arco-text-3">{ta("routeBuilderHint")}</span>
          </div>
          <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Select
              id="cost-builder-mode"
              label={ta("routeBuilderMode")}
              value={builderMode}
              onChange={(value) => setBuilderMode(value as CostBuilderMode)}
            >
              <SelectOption value="token">{ta("routeModeToken")}</SelectOption>
              <SelectOption value="fixed">{ta("routeModeFixed")}</SelectOption>
              <SelectOption value="monthly">{ta("routeModeMonthly")}</SelectOption>
            </Select>
            <Select
              id="cost-builder-currency"
              label={ta("currencyLabel")}
              value={builderCurrency}
              onChange={(value) => setBuilderCurrency(value as "CNY" | "USD")}
            >
              <SelectOption value="CNY">CNY</SelectOption>
              <SelectOption value="USD">USD</SelectOption>
            </Select>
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
          </div>
          <div className="mt-3 flex justify-end">
            <Button type="button" size="sm" variant="secondary" data-testid="apply-cost-builder-btn" onClick={applyBuilder}>
              {ta("routeBuilderApply")}
            </Button>
          </div>
          {builderMsg ? <div className="mt-2 text-[12px] text-arco-success-6">{builderMsg}</div> : null}
        </div>

        <div className="sm:col-span-2">
          <TextArea
            id="route-cost-spec"
            label={ta("routeCostSpecLabel")}
            rows={4}
            value={costSpec}
            onChange={(e) => setCostSpec(e.target.value)}
            className="tabular-mono"
            required
          />
        </div>
      </form>
    </Drawer>
  );
}
