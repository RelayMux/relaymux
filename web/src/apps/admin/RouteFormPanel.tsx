import { type FormEvent, useState } from "react";
import { Button, Input, Panel } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import type { AdminProvider, AdminRouteWithProvider } from "./types";

const DEFAULT_COST_SPEC =
  '{"v":1,"currency":"CNY","items":[{"meter":"input_tokens","basis":1000000,"tiers":[{"price_micro":5000000}]},{"meter":"output_tokens","basis":1000000,"tiers":[{"price_micro":20000000}]}]}';

export function RouteFormPanel({
  modelId,
  providers,
  editing,
  onSaved,
  onClose,
}: {
  modelId: string;
  providers: AdminProvider[];
  editing: AdminRouteWithProvider["route"] | null;
  onSaved: () => Promise<void>;
  onClose: () => void;
}) {
  const [providerId, setProviderId] = useState(editing?.provider_id ?? providers[0]?.id ?? "");
  const [upstreamModel, setUpstreamModel] = useState(editing?.upstream_model ?? "");
  const [priority, setPriority] = useState(String(editing?.priority ?? 10));
  const [weight, setWeight] = useState(String(editing?.weight ?? 100));
  const [zone, setZone] = useState(editing?.zone ?? "");
  const [pluginId, setPluginId] = useState(editing?.plugin_id ?? "");
  const [pluginConfig, setPluginConfig] = useState(editing?.plugin_config_json || "{}");
  const [costSpec, setCostSpec] = useState(editing?.cost_spec_json || DEFAULT_COST_SPEC);
  const [allowLossy, setAllowLossy] = useState(editing?.allow_lossy_failover ?? false);
  const [enabled, setEnabled] = useState(editing?.enabled ?? true);
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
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
      setErrMsg(err instanceof ApiError ? `${err.code}: ${err.message}` : "Failed to save route");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Panel className="p-4">
      <h2 className="text-[14px] font-medium text-primary">
        {editing ? `Edit Route ${editing.id} (Rev ${editing.cost_revision})` : `Attach Provider Route to ${modelId}`}
      </h2>
      {errMsg ? (
        <div role="alert" className="mt-2 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}
      <form onSubmit={handleSubmit} className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-3">
        {!editing ? (
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">Provider</label>
            <select
              value={providerId}
              onChange={(e) => setProviderId(e.target.value)}
              className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
              required
            >
              {providers.map((p) => (
                <option key={p.id} value={p.id}>{p.name}</option>
              ))}
            </select>
          </div>
        ) : null}
        <Input label="Upstream Model" value={upstreamModel} onChange={(e) => setUpstreamModel(e.target.value)} placeholder="claude-sonnet-4-6" required className="tabular-mono" />
        <Input label="Zone" value={zone} onChange={(e) => setZone(e.target.value)} placeholder="global / cn" />
        <Input label="Priority" type="number" value={priority} onChange={(e) => setPriority(e.target.value)} className="tabular-mono" />
        <Input label="Weight" type="number" value={weight} onChange={(e) => setWeight(e.target.value)} className="tabular-mono" />
        <Input label="Plugin ID (Multimodal)" value={pluginId} onChange={(e) => setPluginId(e.target.value)} placeholder="fal-video / openai-images" className="tabular-mono" />
        <Input label="Plugin Config JSON" value={pluginConfig} onChange={(e) => setPluginConfig(e.target.value)} placeholder="{}" className="tabular-mono" containerClassName="md:col-span-2" />
        <div className="flex flex-wrap items-center gap-4 pt-5 text-[12px] text-secondary">
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={allowLossy} onChange={(e) => setAllowLossy(e.target.checked)} />
            <span>allow_lossy_failover</span>
          </label>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
            <span>Enabled</span>
          </label>
        </div>
        <div className="md:col-span-3 flex flex-col gap-1.5">
          <label className="text-[12px] font-medium text-secondary">Procurement cost_spec_json</label>
          <textarea
            rows={3}
            value={costSpec}
            onChange={(e) => setCostSpec(e.target.value)}
            className="rounded-control border border-hairline bg-panel p-2 text-[12px] text-primary tabular-mono"
            required
          />
        </div>
        <div className="md:col-span-3 flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary" disabled={busy}>
            {busy ? "Publishing..." : editing ? "Update Route" : "Publish Route"}
          </Button>
        </div>
      </form>
    </Panel>
  );
}
