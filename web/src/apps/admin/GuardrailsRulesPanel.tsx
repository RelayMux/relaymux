import { Pencil, Plus, ShieldAlert, Trash2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import { RuleFormDrawer } from "./RuleFormDrawer";
import type { AdminGuardrailRule } from "./types";

export function GuardrailsRulesPanel() {
  const ta = useAdminText();
  const [rules, setRules] = useState<AdminGuardrailRule[]>([]);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editingRule, setEditingRule] = useState<AdminGuardrailRule | null>(null);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const loadRules = useCallback(async () => {
    const res = await apiRequest<{ data: AdminGuardrailRule[] }>("/api/v1/admin/guardrails/rules");
    setRules(res.data ?? []);
  }, []);

  useEffect(() => {
    void loadRules();
  }, [loadRules]);

  function openCreate() {
    setEditingRule(null);
    setDrawerOpen(true);
    setErrMsg("");
    setMsg("");
  }

  function openEdit(rule: AdminGuardrailRule) {
    setEditingRule(rule);
    setDrawerOpen(true);
    setErrMsg("");
    setMsg("");
  }

  function closeDrawer() {
    setDrawerOpen(false);
    setEditingRule(null);
  }

  async function handleSaved(editing: boolean) {
    closeDrawer();
    setMsg(ta(editing ? "ruleUpdatedMsg" : "ruleCreatedMsg"));
    await loadRules();
  }

  async function handleDeleteRule(id: string) {
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest(`/api/v1/admin/guardrails/rules/${encodeURIComponent(id)}`, {
        method: "DELETE",
      });
      setMsg(ta("ruleDeletedMsg"));
      if (editingRule?.id === id) closeDrawer();
      await loadRules();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("ruleDeleteFailed"));
    }
  }

  const ruleCols: ColumnDef<AdminGuardrailRule>[] = [
    {
      key: "name",
      header: ta("ruleCol"),
      sortable: true,
      sortValue: (r) => r.name,
      cell: (r) => <span className="font-medium text-primary">{r.name}</span>,
    },
    { key: "kind", header: ta("kindLabel"), cell: (r) => <Badge tone="neutral">{adminEnumLabel(ta, r.kind)}</Badge> },
    { key: "pattern", header: ta("patternCol"), mono: true, cell: (r) => r.pattern },
    { key: "scope", header: ta("scopeCol"), cell: (r) => adminEnumLabel(ta, r.scope) },
    {
      key: "action",
      header: ta("actionCol"),
      cell: (r) => <Badge tone={r.action === "enforce" ? "danger" : "warning"}>{adminEnumLabel(ta, r.action)}</Badge>,
    },
    {
      key: "enabled",
      header: ta("ruleEnabled"),
      cell: (r) => <Badge tone={r.enabled ? "healthy" : "neutral"}>{r.enabled ? ta("stateOn") : ta("stateOff")}</Badge>,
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
            onClick={() => openEdit(r)}
            aria-label={`${ta("ruleEdit")} ${r.name}`}
            data-testid="edit-guardrail-rule-btn"
          >
            <Pencil className="h-3.5 w-3.5 text-secondary" />
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onClick={() => void handleDeleteRule(r.id)}
            aria-label={ta("ariaDeleteName").replace("{name}", r.name)}
          >
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <>
      <Panel>
        <PanelHeader
          title={ta("guardrailsRulesTitle")}
          action={
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone="accent">
                <ShieldAlert className="mr-1 inline h-3 w-3" />
                {ta("guardrailsLinearRe2")}
              </Badge>
              <Button size="sm" variant="primary" data-testid="create-rule" onClick={openCreate}>
                <Plus className="h-3.5 w-3.5" />
                <span>{ta("addRuleBtn")}</span>
              </Button>
            </div>
          }
        />
        {msg ? (
          <div className="mx-5 mt-4 rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[14px] text-healthy">
            {msg}
          </div>
        ) : null}
        {errMsg ? (
          <div role="alert" className="mx-5 mt-4 rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">
            {errMsg}
          </div>
        ) : null}
        <div className="overflow-x-auto p-4 md:p-5">
          <DataTable
            columns={ruleCols}
            rows={rules}
            rowKey={(r) => r.id}
            emptyMessage={ta("rulesEmpty")}
            framed={false}
          />
        </div>
      </Panel>
      <RuleFormDrawer
        open={drawerOpen}
        editing={editingRule}
        onClose={closeDrawer}
        onSaved={handleSaved}
      />
    </>
  );
}
