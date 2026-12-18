import { ShieldCheck } from "lucide-react";
import { type FormEvent, useEffect, useMemo, useState } from "react";
import { Button, Drawer, Input, ModelScopePicker, type ModelScopeOption } from "@/components/ui";
import { Checkbox } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { useCommerceText } from "./commerceI18n";
import type { AdminAccessTier, AdminModel } from "./types";

export function TierFormDrawer({
  open,
  tier,
  models,
  onClose,
  onSaved,
}: {
  open: boolean;
  tier: AdminAccessTier | null;
  models: AdminModel[];
  onClose: () => void;
  onSaved: (message: string) => Promise<void> | void;
}) {
  const ta = useCommerceText();
  const [slug, setSlug] = useState("");
  const [name, setName] = useState("");
  const [allowedModels, setAllowedModels] = useState<string[]>(["*"]);
  const [rpm, setRpm] = useState("120");
  const [concurrency, setConcurrency] = useState("10");
  const [asyncTasks, setAsyncTasks] = useState("5");
  const [isDefault, setIsDefault] = useState(false);
  const [sortOrder, setSortOrder] = useState("0");
  const [saving, setSaving] = useState(false);
  const [errMsg, setErrMsg] = useState("");
  const modelOptions = useMemo<ModelScopeOption[]>(
    () =>
      models.map((m) => ({
        id: m.id,
        displayName: m.display_name,
        modality: m.modality,
        accessMode: m.access_mode,
      })),
    [models],
  );

  useEffect(() => {
    if (!open) return;
    setErrMsg("");
    setSaving(false);
    if (tier) {
      setSlug(tier.slug);
      setName(tier.name);
      setAllowedModels(tier.allowed_models.length ? tier.allowed_models : ["*"]);
      setRpm(String(tier.rpm_limit));
      setConcurrency(String(tier.max_concurrency));
      setAsyncTasks(String(tier.max_async_tasks));
      setIsDefault(Boolean(tier.is_default));
      setSortOrder(String(tier.sort_order));
    } else {
      setSlug("");
      setName("");
      setAllowedModels(["*"]);
      setRpm("120");
      setConcurrency("10");
      setAsyncTasks("5");
      setIsDefault(false);
      setSortOrder("0");
    }
  }, [open, tier]);

  function handleOpenChange(next: boolean) {
    if (next || saving) return;
    setErrMsg("");
    onClose();
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (saving) return;
    setErrMsg("");
    setSaving(true);
    try {
      const body = {
        slug: slug.trim(),
        name: name.trim(),
        allowed_models: allowedModels.length ? allowedModels : ["*"],
        rpm_limit: Number(rpm || 60),
        max_concurrency: Number(concurrency || 5),
        max_async_tasks: Number(asyncTasks || 0),
        is_default: isDefault,
        sort_order: Number(sortOrder || 0),
      };
      let message: string;
      if (tier) {
        await apiRequest(`/api/v1/admin/tiers/${tier.id}`, {
          method: "PUT",
          body,
        });
        message = ta("tierUpdatedMsg").replace("{name}", name.trim());
      } else {
        await apiRequest("/api/v1/admin/tiers", { method: "POST", body });
        message = ta("tierCreatedMsg").replace("{name}", name.trim());
      }
      await onSaved(message);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("tierSaveFailed"));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Drawer
      open={open}
      width={560}
      onOpenChange={handleOpenChange}
      title={tier ? ta("tierUpdateBtn") : ta("tierCreateBtn")}
      subtitle={ta("commerceTierCreateDesc")}
      footer={
        <>
          <Button variant="ghost" disabled={saving} onClick={onClose}>
            {ta("cancel")}
          </Button>
          <Button
            type="submit"
            form="tier-form"
            variant="primary"
            loading={saving}
            data-testid="save-tier-btn"
          >
            <ShieldCheck className="h-3.5 w-3.5" />
            <span>{tier ? ta("tierUpdateBtn") : ta("tierCreateBtn")}</span>
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div
          role="alert"
          className="mb-4 rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6"
        >
          {errMsg}
        </div>
      ) : null}
      <form id="tier-form" onSubmit={handleSubmit} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Input
          id="tier-slug"
          label={ta("slugLabel")}
          value={slug}
          onChange={(e) => setSlug(e.target.value)}
          placeholder={ta("commerceTierSlugPlaceholder")}
          required
          className="tabular-mono"
        />
        <Input
          id="tier-name"
          label={ta("displayNameLabel")}
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder={ta("displayNamePlaceholder")}
          required
        />
        <ModelScopePicker
          id="tier-models"
          label={ta("allowedModelsLabel")}
          models={modelOptions}
          value={allowedModels}
          onChange={setAllowedModels}
          disabled={saving}
          className="sm:col-span-2"
        />
        <Input
          id="tier-rpm"
          label={ta("rpmLimitLabel")}
          type="number"
          value={rpm}
          onChange={(e) => setRpm(e.target.value)}
          className="tabular-mono"
        />
        <Input
          id="tier-concurrency"
          label={ta("maxConcurrencyLabel")}
          type="number"
          value={concurrency}
          onChange={(e) => setConcurrency(e.target.value)}
          className="tabular-mono"
        />
        <Input
          id="tier-async"
          label={ta("tierMaxAsyncTasks")}
          type="number"
          value={asyncTasks}
          onChange={(e) => setAsyncTasks(e.target.value)}
          className="tabular-mono"
        />
        <Input
          id="tier-sort"
          label={ta("sortOrder")}
          type="number"
          value={sortOrder}
          onChange={(e) => setSortOrder(e.target.value)}
          className="tabular-mono"
        />
        <div className="sm:col-span-2">
          <Checkbox checked={isDefault} onChange={(e) => setIsDefault(e.target.checked)}>
            {ta("tierIsDefault")}
          </Checkbox>
        </div>
      </form>
    </Drawer>
  );
}
