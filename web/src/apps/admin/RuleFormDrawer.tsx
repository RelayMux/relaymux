import { type FormEvent, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminCatalogText } from "./catalogText";
import { GuardrailsCategoryPicker } from "./GuardrailsCategoryPicker";
import { useAdminText } from "./i18n";
import type { AdminGuardrailRule } from "./types";

export function RuleFormDrawer({
  open,
  editing,
  categories,
  settingsBusy,
  onCreateCategory,
  onDeleteCategory,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing: AdminGuardrailRule | null;
  categories: string[];
  settingsBusy: boolean;
  onCreateCategory: (category: string) => Promise<void>;
  onDeleteCategory: (category: string) => Promise<void>;
  onClose: () => void;
  onSaved: (editing: boolean) => Promise<void> | void;
}) {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const busyRef = useRef(false);
  const [ruleName, setRuleName] = useState("");
  const [rulePattern, setRulePattern] = useState("");
  const [ruleCategory, setRuleCategory] = useState("");
  const [ruleScope, setRuleScope] = useState<"pre" | "post" | "both">("both");
  const [ruleAction, setRuleAction] = useState<"shadow" | "enforce">("enforce");
  const [ruleEnabled, setRuleEnabled] = useState(true);
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);
  const legacy = editing?.kind === "regex";

  useEffect(() => {
    setErrMsg("");
    if (!open) return;
    if (editing) {
      setRuleName(editing.name);
      setRulePattern(editing.pattern);
      setRuleCategory(editing.category);
      setRuleScope(editing.scope);
      setRuleAction(editing.action);
      setRuleEnabled(editing.enabled);
      return;
    }
    setRuleName("");
    setRulePattern("");
    setRuleCategory("");
    setRuleScope("both");
    setRuleAction("enforce");
    setRuleEnabled(true);
  }, [open, editing]);

  async function handleSaveRule(e: FormEvent) {
    e.preventDefault();
    if (busyRef.current || settingsBusy || (legacy && !editing.enabled)) return;
    setErrMsg("");
    busyRef.current = true;
    setBusy(true);
    try {
      const body = {
        name: ruleName.trim(),
        kind: "keyword",
        pattern: rulePattern.trim(),
        category: ruleCategory,
        scope: ruleScope,
        action: ruleAction,
        enabled: ruleEnabled,
      };
      if (editing) {
        await apiRequest(`/api/v1/admin/guardrails/rules/${encodeURIComponent(editing.id)}`, {
          method: "PUT",
          body: legacy ? { enabled: false } : body,
        });
      } else {
        await apiRequest("/api/v1/admin/guardrails/rules", { method: "POST", body });
      }
      await onSaved(Boolean(editing));
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("ruleSaveFailed"));
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy && !settingsBusy) onClose();
      }}
      title={editing ? tc("catalogRuleEditTitle").replace("{name}", editing.name) : tc("catalogRuleNewTitle")}
      subtitle={legacy ? undefined : tc("catalogRuleFormSubtitle")}
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy || settingsBusy}>
            {ta("cancel")}
          </Button>
          {!legacy || editing.enabled ? <Button
            type="submit"
            form="rule-form"
            variant="primary"
            data-testid="add-guardrail-rule-btn"
            loading={busy}
            disabled={busy || settingsBusy}
          >
            {legacy ? ta("guardrailsDisableLegacy") : editing ? ta("ruleUpdate") : ta("addRuleBtn")}
          </Button> : null}
        </>
      }
    >
      {errMsg ? (
        <div role="alert" className="mb-3 rounded-md bg-negative-bg px-3 py-1.5 text-[12px] text-negative-fg">
          {errMsg}
        </div>
      ) : null}
      {legacy ? <p className="mb-3 text-[13px] text-warning-fg">{ta("guardrailsLegacyGuidance")}</p> : null}
      <form id="rule-form" onSubmit={handleSaveRule} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Input
          id="rule-name"
          label={ta("ruleNameLabel")}
          value={ruleName}
          onChange={(e) => setRuleName(e.target.value)}
          placeholder={ta("ruleNamePlaceholder")}
          required
          readOnly={legacy}
          containerClassName="sm:col-span-2"
        />
        <Input
          id="rule-pattern"
          label={ta("patternLabel")}
          value={rulePattern}
          onChange={(e) => setRulePattern(e.target.value)}
          placeholder={ta("rulePatternPlaceholder")}
          required
          readOnly={legacy}
          className="tabular-mono"
          containerClassName="sm:col-span-2"
        />
        <div className="sm:col-span-2">
          <GuardrailsCategoryPicker
            id="rule-category"
            value={ruleCategory}
            categories={categories}
            savedCategory={editing?.category}
            disabled={busy || settingsBusy}
            readOnly={legacy}
            onChange={setRuleCategory}
            onCreate={onCreateCategory}
            onDelete={onDeleteCategory}
          />
        </div>
        <Select
          id="rule-scope"
          label={ta("scopeCol")}
          value={ruleScope}
          onChange={(value) => setRuleScope(value as "pre" | "post" | "both")}
          disabled={legacy}
        >
          <SelectOption value="both">{ta("ruleScopeBoth")}</SelectOption>
          <SelectOption value="pre">{ta("ruleScopePre")}</SelectOption>
          <SelectOption value="post">{ta("ruleScopePost")}</SelectOption>
        </Select>
        <Select
          id="rule-action"
          label={ta("actionCol")}
          value={ruleAction}
          onChange={(value) => setRuleAction(value as "shadow" | "enforce")}
          disabled={legacy}
        >
          <SelectOption value="enforce">{ta("ruleActionEnforce")}</SelectOption>
          <SelectOption value="shadow">{ta("ruleActionShadow")}</SelectOption>
        </Select>
        <div className="flex items-end pb-2">
          <Checkbox checked={ruleEnabled} onChange={(e) => setRuleEnabled(e.target.checked)} disabled={legacy}>
            {ta("ruleEnabled")}
          </Checkbox>
        </div>
      </form>
    </Drawer>
  );
}
