import { type FormEvent, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminCatalogText } from "./catalogText";
import { useAdminText } from "./i18n";
import type { AdminGuardrailRule } from "./types";

export function RuleFormDrawer({
  open,
  editing,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing: AdminGuardrailRule | null;
  onClose: () => void;
  onSaved: (editing: boolean) => Promise<void> | void;
}) {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const busyRef = useRef(false);
  const [ruleName, setRuleName] = useState("");
  const [ruleKind, setRuleKind] = useState<"keyword" | "regex">("keyword");
  const [rulePattern, setRulePattern] = useState("");
  const [ruleCategory, setRuleCategory] = useState("policy");
  const [ruleScope, setRuleScope] = useState<"pre" | "post" | "both">("both");
  const [ruleAction, setRuleAction] = useState<"shadow" | "enforce">("enforce");
  const [ruleEnabled, setRuleEnabled] = useState(true);
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setErrMsg("");
    if (!open) return;
    if (editing) {
      setRuleName(editing.name);
      setRuleKind(editing.kind);
      setRulePattern(editing.pattern);
      setRuleCategory(editing.category);
      setRuleScope(editing.scope);
      setRuleAction(editing.action);
      setRuleEnabled(editing.enabled);
      return;
    }
    setRuleName("");
    setRuleKind("keyword");
    setRulePattern("");
    setRuleCategory("policy");
    setRuleScope("both");
    setRuleAction("enforce");
    setRuleEnabled(true);
  }, [open, editing]);

  async function handleSaveRule(e: FormEvent) {
    e.preventDefault();
    if (busyRef.current) return;
    setErrMsg("");
    busyRef.current = true;
    setBusy(true);
    try {
      const body = {
        name: ruleName.trim(),
        kind: ruleKind,
        pattern: rulePattern.trim(),
        category: ruleCategory.trim() || "policy",
        scope: ruleScope,
        action: ruleAction,
        enabled: ruleEnabled,
      };
      if (editing) {
        await apiRequest(`/api/v1/admin/guardrails/rules/${encodeURIComponent(editing.id)}`, {
          method: "PUT",
          body,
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
        if (!next) onClose();
      }}
      title={editing ? tc("catalogRuleEditTitle").replace("{name}", editing.name) : tc("catalogRuleNewTitle")}
      subtitle={tc("catalogRuleFormSubtitle")}
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
            {ta("cancel")}
          </Button>
          <Button
            type="submit"
            form="rule-form"
            variant="primary"
            data-testid="add-guardrail-rule-btn"
            loading={busy}
            disabled={busy}
          >
            {editing ? ta("ruleUpdate") : ta("addRuleBtn")}
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div role="alert" className="mb-3 rounded-arco-medium bg-arco-danger-light-1 px-3 py-1.5 text-[12px] text-arco-danger-6">
          {errMsg}
        </div>
      ) : null}
      <form id="rule-form" onSubmit={handleSaveRule} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Input
          id="rule-name"
          label={ta("ruleNameLabel")}
          value={ruleName}
          onChange={(e) => setRuleName(e.target.value)}
          placeholder={ta("ruleNamePlaceholder")}
          required
        />
        <Select
          id="rule-kind"
          label={ta("kindLabel")}
          value={ruleKind}
          onChange={(value) => setRuleKind(value as "keyword" | "regex")}
        >
          <SelectOption value="keyword">{ta("ruleKindKeyword")}</SelectOption>
          <SelectOption value="regex">{ta("ruleKindRegex")}</SelectOption>
        </Select>
        <Input
          id="rule-pattern"
          label={ta("patternLabel")}
          value={rulePattern}
          onChange={(e) => setRulePattern(e.target.value)}
          placeholder={ta("rulePatternPlaceholder")}
          required
          className="tabular-mono"
          containerClassName="sm:col-span-2"
        />
        <Input
          id="rule-category"
          label={ta("categoryLabel")}
          value={ruleCategory}
          onChange={(e) => setRuleCategory(e.target.value)}
          placeholder={tc("catalogRuleCategoryPlaceholder")}
        />
        <Select
          id="rule-scope"
          label={ta("scopeCol")}
          value={ruleScope}
          onChange={(value) => setRuleScope(value as "pre" | "post" | "both")}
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
        >
          <SelectOption value="enforce">{ta("ruleActionEnforce")}</SelectOption>
          <SelectOption value="shadow">{ta("ruleActionShadow")}</SelectOption>
        </Select>
        <div className="flex items-end pb-2">
          <Checkbox checked={ruleEnabled} onChange={(e) => setRuleEnabled(e.target.checked)}>
            {ta("ruleEnabled")}
          </Checkbox>
        </div>
      </form>
    </Drawer>
  );
}
