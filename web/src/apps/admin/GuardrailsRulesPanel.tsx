import { Pencil, Plus, ShieldAlert, Trash2 } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminText } from "./i18n";
import type { AdminGuardrailRule } from "./types";

export function GuardrailsRulesPanel() {
  const ta = useAdminText();
  const [rules, setRules] = useState<AdminGuardrailRule[]>([]);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [ruleName, setRuleName] = useState("");
  const [ruleKind, setRuleKind] = useState<"keyword" | "regex">("keyword");
  const [rulePattern, setRulePattern] = useState("");
  const [ruleCategory, setRuleCategory] = useState("policy");
  const [ruleScope, setRuleScope] = useState<"pre" | "post" | "both">("both");
  const [ruleAction, setRuleAction] = useState<"shadow" | "enforce">("enforce");
  const [ruleEnabled, setRuleEnabled] = useState(true);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  const loadRules = useCallback(async () => {
    const res = await apiRequest<{ data: AdminGuardrailRule[] }>("/api/v1/admin/guardrails/rules");
    setRules(res.data ?? []);
  }, []);

  useEffect(() => {
    void loadRules();
  }, [loadRules]);

  function resetForm() {
    setEditingId(null);
    setRuleName("");
    setRuleKind("keyword");
    setRulePattern("");
    setRuleCategory("policy");
    setRuleScope("both");
    setRuleAction("enforce");
    setRuleEnabled(true);
  }

  function startEdit(rule: AdminGuardrailRule) {
    setEditingId(rule.id);
    setRuleName(rule.name);
    setRuleKind(rule.kind);
    setRulePattern(rule.pattern);
    setRuleCategory(rule.category);
    setRuleScope(rule.scope);
    setRuleAction(rule.action);
    setRuleEnabled(rule.enabled);
    setErrMsg("");
    setMsg("");
  }

  async function handleSaveRule(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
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
      if (editingId) {
        await apiRequest(`/api/v1/admin/guardrails/rules/${encodeURIComponent(editingId)}`, {
          method: "PUT",
          body,
        });
        setMsg(ta("ruleUpdatedMsg"));
      } else {
        await apiRequest("/api/v1/admin/guardrails/rules", { method: "POST", body });
        setMsg("Guardrail RE2 rule created.");
      }
      resetForm();
      await loadRules();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to save rule");
    } finally {
      setBusy(false);
    }
  }

  async function handleDeleteRule(id: string) {
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest(`/api/v1/admin/guardrails/rules/${encodeURIComponent(id)}`, {
        method: "DELETE",
      });
      setMsg("Guardrail rule deleted.");
      if (editingId === id) resetForm();
      await loadRules();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to delete rule");
    }
  }

  const ruleCols: ColumnDef<AdminGuardrailRule>[] = [
    { key: "name", header: "Rule", cell: (r) => <span className="font-medium text-primary">{r.name}</span> },
    { key: "kind", header: "Kind", cell: (r) => <Badge tone="neutral">{r.kind}</Badge> },
    { key: "pattern", header: "Pattern (RE2)", mono: true, cell: (r) => r.pattern },
    { key: "scope", header: "Scope", mono: true, cell: (r) => r.scope },
    {
      key: "action",
      header: "Action",
      cell: (r) => <Badge tone={r.action === "enforce" ? "danger" : "warning"}>{r.action}</Badge>,
    },
    {
      key: "enabled",
      header: ta("ruleEnabled"),
      cell: (r) => <Badge tone={r.enabled ? "healthy" : "neutral"}>{r.enabled ? "On" : "Off"}</Badge>,
    },
    {
      key: "actions",
      header: "",
      align: "right",
      cell: (r) => (
        <div className="flex items-center justify-end gap-1">
          <Button
            size="sm"
            variant="ghost"
            onClick={() => startEdit(r)}
            aria-label={`${ta("ruleEdit")} ${r.name}`}
            data-testid="edit-guardrail-rule-btn"
          >
            <Pencil className="h-3.5 w-3.5 text-secondary" />
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onClick={() => void handleDeleteRule(r.id)}
            aria-label={`Delete ${r.name}`}
          >
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <Panel>
      <PanelHeader
        title="Content Guardrails RE2 Ruleset"
        action={
          <Badge tone="accent">
            <ShieldAlert className="mr-1 inline h-3 w-3" />
            Linear-Time RE2
          </Badge>
        }
      />
      {msg ? (
        <div className="mx-4 mt-3 rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="mx-4 mt-3 rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}
      <form
        onSubmit={handleSaveRule}
        className="grid grid-cols-1 gap-3 border-b border-hairline p-4 md:grid-cols-6"
      >
        <Input
          label="Rule Name"
          value={ruleName}
          onChange={(e) => setRuleName(e.target.value)}
          placeholder="Block Secret Token"
          required
        />
        <div className="flex flex-col gap-1.5">
          <label className="text-[12px] font-medium text-secondary">Kind</label>
          <select
            value={ruleKind}
            onChange={(e) => setRuleKind(e.target.value as "keyword" | "regex")}
            className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
          >
            <option value="keyword">keyword</option>
            <option value="regex">regex (RE2)</option>
          </select>
        </div>
        <Input
          label="Pattern"
          value={rulePattern}
          onChange={(e) => setRulePattern(e.target.value)}
          placeholder="keyword or \\bregex\\b"
          required
          className="tabular-mono"
          containerClassName="md:col-span-2"
        />
        <Input
          label="Category"
          value={ruleCategory}
          onChange={(e) => setRuleCategory(e.target.value)}
          placeholder="policy / pii"
        />
        <div className="flex flex-col gap-1.5">
          <label className="text-[12px] font-medium text-secondary">Scope / Action</label>
          <div className="flex gap-1.5">
            <select
              value={ruleScope}
              onChange={(e) => setRuleScope(e.target.value as "pre" | "post" | "both")}
              className="h-8 w-1/2 rounded-control border border-hairline bg-panel px-1.5 text-[12px] text-primary"
            >
              <option value="both">both</option>
              <option value="pre">pre</option>
              <option value="post">post</option>
            </select>
            <select
              value={ruleAction}
              onChange={(e) => setRuleAction(e.target.value as "shadow" | "enforce")}
              className="h-8 w-1/2 rounded-control border border-hairline bg-panel px-1.5 text-[12px] text-primary"
            >
              <option value="enforce">enforce</option>
              <option value="shadow">shadow</option>
            </select>
          </div>
        </div>
        <div className="flex flex-wrap items-end justify-between gap-2 md:col-span-6">
          <label className="flex items-center gap-2 text-[12px] text-secondary">
            <input
              type="checkbox"
              checked={ruleEnabled}
              onChange={(e) => setRuleEnabled(e.target.checked)}
            />
            <span>{ta("ruleEnabled")}</span>
          </label>
          <div className="flex items-center gap-2">
            {editingId ? (
              <Button type="button" size="sm" variant="ghost" onClick={resetForm}>
                {ta("cancel")}
              </Button>
            ) : null}
            <Button type="submit" size="sm" variant="primary" disabled={busy} data-testid="add-guardrail-rule-btn">
              <Plus className="h-3.5 w-3.5" />
              <span>{editingId ? ta("ruleUpdate") : "Add Rule"}</span>
            </Button>
          </div>
        </div>
      </form>
      <div className="overflow-x-auto p-3">
        <DataTable
          columns={ruleCols}
          rows={rules}
          rowKey={(r) => r.id}
          emptyMessage="No guardrail rules defined."
          className="border-0"
        />
      </div>
    </Panel>
  );
}
