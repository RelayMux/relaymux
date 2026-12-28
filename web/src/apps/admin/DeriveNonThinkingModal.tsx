import { type FormEvent, useState } from "react";
import { Button, Input, Modal } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminCatalogText } from "./catalogText";
import type { AdminMessageKey } from "./i18n";
import { mergeCapabilitiesJSON } from "./modelReasoningForm";
import type { AdminModel, AdminRouteWithProvider } from "./types";

export function DeriveNonThinkingModal({
  source,
  routes,
  ta,
  onClose,
  onDerived,
}: {
  source: AdminModel;
  routes: AdminRouteWithProvider[];
  ta: (key: AdminMessageKey) => string;
  onClose: () => void;
  onDerived: (newModelId: string, failedRoutes: number) => Promise<void>;
}) {
  const tc = useAdminCatalogText();
  const enabledRoutes = routes.filter((item) => item.route.enabled);
  const [newId, setNewId] = useState(`${source.id}-fast`);
  const [displayName, setDisplayName] = useState(`${source.display_name || source.id} (Non-Thinking)`);
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    const trimmedId = newId.trim();
    if (!trimmedId || trimmedId === source.id) {
      setErrMsg(tc("deriveNonThinkingSameIdErr"));
      return;
    }
    setErrMsg("");
    setBusy(true);
    try {
      const capabilitiesJSON = mergeCapabilitiesJSON(source.capabilities_json, {
        mode: "disabled",
        supportsReasoning: false,
        allowNoThinkingSuffix: false,
      });
      const refPricing = source.reference_pricing;
      const refBody =
        source.billing_mode === "per_token" && refPricing?.pricing_mode === "follow_reference"
          ? {
              pricing_mode: "follow_reference" as const,
              reference_model: refPricing.reference_model,
              reference_source: refPricing.reference_source,
              multiplier_ppm: refPricing.multiplier_ppm,
            }
          : {};
      await apiRequest<AdminModel>("/api/v1/admin/models", {
        method: "POST",
        body: {
          id: trimmedId,
          display_name: displayName.trim() || trimmedId,
          modality: source.modality,
          access_mode: source.access_mode,
          routing_strategy: source.routing_strategy,
          sticky_enabled: source.sticky_enabled,
          sticky_ttl_sec: source.sticky_ttl_sec,
          billing_mode: source.billing_mode,
          input_micro_per_1m: source.input_micro_per_1m,
          output_micro_per_1m: source.output_micro_per_1m,
          cache_read_micro_per_1m: source.cache_read_micro_per_1m,
          cache_write_micro_per_1m: source.cache_write_micro_per_1m,
          fixed_micro: source.fixed_micro,
          min_hold_micro: source.min_hold_micro,
          retail_spec_json: source.retail_spec_json,
          capabilities_json: capabilitiesJSON,
          sort_order: source.sort_order,
          visible_in_storefront: source.visible_in_storefront,
          enabled: source.enabled,
          ...refBody,
        },
      });

      let failedRoutes = 0;
      for (const item of enabledRoutes) {
        try {
          await apiRequest(`/api/v1/admin/models/${encodeURIComponent(trimmedId)}/routes`, {
            method: "POST",
            body: {
              provider_id: item.route.provider_id,
              upstream_model: item.route.upstream_model,
              priority: item.route.priority,
              weight: item.route.weight,
              zone: item.route.zone,
              cost_spec_json: item.route.cost_spec_json,
              monthly_contract_id: item.route.monthly_contract_id,
              plugin_id: item.route.plugin_id,
              plugin_config_json: item.route.plugin_config_json,
              allow_lossy_failover: item.route.allow_lossy_failover,
              enabled: true,
            },
          });
        } catch {
          failedRoutes++;
        }
      }
      await onDerived(trimmedId, failedRoutes);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? `${err.code}: ${err.message}` : tc("deriveNonThinkingFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
      title={tc("deriveNonThinkingTitle")}
      description={tc("deriveNonThinkingSubtitle").replace("{id}", source.id)}
      footer={
        <>
          <Button type="button" variant="ghost" disabled={busy} onClick={onClose}>
            {ta("cancel")}
          </Button>
          <Button type="submit" form="derive-non-thinking-form" variant="primary" loading={busy} disabled={busy}>
            {tc("deriveNonThinkingSubmit")}
          </Button>
        </>
      }
    >
      <form id="derive-non-thinking-form" onSubmit={handleSubmit} className="space-y-3">
        <Input
          id="derive-model-id"
          label={tc("deriveNonThinkingNewIdLabel")}
          value={newId}
          onChange={(e) => setNewId(e.target.value)}
          placeholder="deepseek-chat"
          required
          className="tabular-mono"
        />
        <Input
          id="derive-model-name"
          label={tc("deriveNonThinkingNewNameLabel")}
          value={displayName}
          onChange={(e) => setDisplayName(e.target.value)}
          placeholder="DeepSeek Chat"
        />
        <p className="m-0 text-[12px] text-fg-2">
          {tc("deriveNonThinkingRouteSummary").replace("{count}", String(enabledRoutes.length))}
        </p>
        {errMsg ? (
          <div role="alert" className="rounded-md bg-negative-bg px-3 py-2 text-[12px] text-negative-fg">
            {errMsg}
          </div>
        ) : null}
      </form>
    </Modal>
  );
}
