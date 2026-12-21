import { Eye, Pencil, Plus, Trash2, X } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  MetricStrip,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { GuardrailsCategoryInput } from "./GuardrailsCategoryPicker";
import { useAdminText } from "./i18n";
import { RuleFormDrawer } from "./RuleFormDrawer";
import { RuleBatchModal } from "./RuleBatchModal";
import type { AdminGuardrailRule } from "./types";
import type { AdminGuardrailStats } from "./types-ops";

export function GuardrailsRulesPanel({
  categories, settingsBusy, stats, onCategoriesChange, refreshStats,
}: {
  categories: string[];
  settingsBusy: boolean;
  stats: AdminGuardrailStats | null;
  onCategoriesChange: (categories: string[]) => Promise<void>;
  refreshStats: () => Promise<void>;
}) {
  const ta = useAdminText();
  const [rules, setRules] = useState<AdminGuardrailRule[]>([]);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editingRule, setEditingRule] = useState<AdminGuardrailRule | null>(null);
  const [kindFilter, setKindFilter] = useState("all");
  const [scopeFilter, setScopeFilter] = useState("all");
  const [categoryFilter, setCategoryFilter] = useState("all");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [batchOpen, setBatchOpen] = useState(false);

  const loadRules = useCallback(async () => {
    const res = await apiRequest<{ data: AdminGuardrailRule[] }>("/api/v1/admin/guardrails/rules");
    setRules(res.data ?? []);
  }, []);

  useEffect(() => {
    void loadRules().catch((error: unknown) => setErrMsg(error instanceof ApiError ? error.message : ta("guardrailsLoadFailed")));
  }, [loadRules, ta]);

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

  function resetFilters() {
    setKindFilter("all");
    setScopeFilter("all");
    setCategoryFilter("all");
  }

  async function handleSaved(editing: boolean) {
    closeDrawer();
    setMsg(ta(editing ? "ruleUpdatedMsg" : "ruleCreatedMsg"));
    await refreshRules();
  }

  async function refreshRules() {
    try {
      await Promise.all([loadRules(), refreshStats()]);
    } catch (error) {
      setErrMsg(error instanceof ApiError ? error.message : ta("guardrailsLoadFailed"));
    }
  }

  async function addCategory(category: string) {
    if (!categories.includes(category)) {
      await onCategoriesChange([...categories, category]);
    }
  }

  async function deleteCategoryPreset(category: string) {
    await onCategoriesChange(categories.filter((item) => item !== category));
    if (!rules.some((rule) => rule.category === category)) {
      setCategoryFilter((filter) => filter === `category:${category}` ? "all" : filter);
    }
  }

  async function removeCategory(category: string) {
    setErrMsg("");
    setMsg("");
    try {
      await deleteCategoryPreset(category);
      setMsg(ta("guardrailsCategoryRemoved"));
    } catch (error) {
      setErrMsg(error instanceof ApiError ? error.message : ta("guardrailsSaveFailed"));
    }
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
      await refreshRules();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("ruleDeleteFailed"));
    }
  }

  const kindOptions = Array.from(new Set(rules.map((r) => r.kind))).filter(Boolean);
  const scopeOptions = Array.from(new Set(rules.map((r) => r.scope))).filter(Boolean);
  const categoryOptions = [...new Set([...categories, ...rules.map((r) => r.category).filter(Boolean)])];
  const activeCategory = categoryOptions.find((category) => `category:${category}` === categoryFilter);
  const filteredRules = rules.filter((r) => {
    const kindMatch = kindFilter === "all" || r.kind === kindFilter;
    const scopeMatch = scopeFilter === "all" || r.scope === scopeFilter;
    return kindMatch && scopeMatch && (activeCategory === undefined || r.category === activeCategory);
  });
  const hasActiveFilters = kindFilter !== "all" || scopeFilter !== "all" || activeCategory !== undefined;

  const ruleCols: ColumnDef<AdminGuardrailRule>[] = [
    {
      key: "name",
      header: ta("ruleCol"),
      sortable: true,
      sortValue: (r) => r.name,
      cell: (r) => <span className="font-medium text-fg">{r.name}</span>,
    },
    {
      key: "kind",
      header: ta("kindLabel"),
      sortable: true,
      sortValue: (r) => r.kind,
      cell: (r) => <Badge tone={r.kind === "regex" ? "warning" : "neutral"}>{adminEnumLabel(ta, r.kind)}</Badge>,
    },
    { key: "pattern", header: ta("patternCol"), mono: true, cell: (r) => r.pattern },
    {
      key: "category",
      header: ta("categoryLabel"),
      sortable: true,
      sortValue: (r) => r.category,
      cell: (r) => r.category ? <Badge>{r.category}</Badge> : "—",
    },
    {
      key: "scope",
      header: ta("scopeCol"),
      sortable: true,
      sortValue: (r) => r.scope,
      cell: (r) => adminEnumLabel(ta, r.scope),
    },
    {
      key: "action",
      header: ta("actionCol"),
      sortable: true,
      sortValue: (r) => r.action,
      cell: (r) => <Badge tone={r.action === "enforce" ? "danger" : "warning"}>{adminEnumLabel(ta, r.action)}</Badge>,
    },
    {
      key: "enabled",
      header: ta("ruleEnabled"),
      sortable: true,
      sortValue: (r) => (r.enabled ? 1 : 0),
      cell: (r) => <Badge tone={r.enabled ? "healthy" : "neutral"}>{r.enabled ? ta("stateOn") : ta("stateOff")}</Badge>,
    },
    {
      key: "actions",
      header: "",
      align: "right",
      hideable: false,
      cell: (r) => (
        <div className="flex items-center justify-end gap-1">
          <Button
            size="sm"
            variant="ghost"
            onClick={() => openEdit(r)}
            aria-label={`${ta(r.kind === "regex" ? "guardrailsViewLegacy" : "ruleEdit")} ${r.name}`}
            data-testid="edit-guardrail-rule-btn"
          >
            {r.kind === "regex" ? <Eye className="h-3.5 w-3.5 text-fg-2" /> : <Pencil className="h-3.5 w-3.5 text-fg-2" />}
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onClick={() => void handleDeleteRule(r.id)}
            aria-label={ta("ariaDeleteName").replace("{name}", r.name)}
          >
            <Trash2 className="h-3.5 w-3.5 text-negative-fg" />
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
              <Button size="sm" variant="secondary" disabled={settingsBusy} onClick={() => {
                setErrMsg("");
                setMsg("");
                setBatchOpen(true);
              }}>
                {ta("guardrailsBatchTitle")}
              </Button>
              <Button size="sm" variant="primary" disabled={settingsBusy} data-testid="create-rule" onClick={openCreate}>
                <Plus className="h-3.5 w-3.5" />
                <span>{ta("addRuleBtn")}</span>
              </Button>
            </div>
          }
        />
        <div className="space-y-4 p-4 md:p-5">
          <section aria-label={ta("guardrailsPerformance")} data-testid="guardrails-performance">
            {stats?.rules_ready ? (
              <MetricStrip compact framed={false} items={[
                { label: ta("guardrailsKeywordCount"), value: String(stats.keyword_count) },
                { label: ta("guardrailsCacheHitRate"), value: stats.cache_hits + stats.cache_misses > 0
                  ? `${(100 * stats.cache_hits / (stats.cache_hits + stats.cache_misses)).toFixed(1)}%` : "—" },
                { label: ta("guardrailsAuditPending"), value: String(stats.audit_queue_depth) },
                { label: ta("guardrailsAuditCompleted"), value: String(stats.audit_completed) },
                { label: ta("guardrailsAuditViolations"), value: String(stats.audit_violations) },
                { label: ta("guardrailsAuditFailures"), value: String(stats.audit_failures) },
                { label: ta("guardrailsAuditDropped"), value: String(stats.audit_dropped) },
              ]} />
            ) : <p className="text-[13px] text-warning-fg">{ta("guardrailsStatsUnavailable")}</p>}
          </section>
          {msg ? (
            <div className="rounded-md bg-positive-bg px-3 py-2 text-[14px] text-positive-fg">
              {msg}
            </div>
          ) : null}
          {errMsg ? (
            <div role="alert" className="rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg">
              {errMsg}
            </div>
          ) : null}
          <section aria-label={ta("guardrailsCategoriesTitle")} className="space-y-3 border-b border-border pb-4">
            <h3 className="text-[14px] font-medium text-fg">{ta("guardrailsCategoriesTitle")}</h3>
            {categories.length ? (
              <div className="flex flex-wrap items-center gap-2">
                {categories.map((category) => (
                  <Badge key={category}>
                    <span className="inline-flex max-w-full items-center gap-1">
                      <span className="break-all">{category}</span>
                      <Button
                        type="button"
                        size="sm"
                        variant="ghost"
                        disabled={settingsBusy}
                        aria-label={ta("ariaDeleteName").replace("{name}", category)}
                        onClick={() => void removeCategory(category)}
                      >
                        <X className="h-3.5 w-3.5" />
                      </Button>
                    </span>
                  </Badge>
                ))}
              </div>
            ) : <p className="text-[13px] text-fg-2">{ta("guardrailsCategoriesEmpty")}</p>}
            <GuardrailsCategoryInput id="guardrails-category-name" disabled={settingsBusy} onCreate={addCategory} />
          </section>
          <div className="grid grid-cols-1 gap-3 border-b border-border pb-4 sm:grid-cols-3">
            <Select
              id="rule-filter-kind"
              label={ta("kindLabel")}
              value={kindFilter}
              onChange={setKindFilter}
            >
              <SelectOption value="all">{ta("logsAll")}</SelectOption>
              {kindOptions.map((kind) => (
                <SelectOption key={kind} value={kind}>
                  {adminEnumLabel(ta, kind)}
                </SelectOption>
              ))}
            </Select>
            <Select
              id="rule-filter-scope"
              label={ta("scopeCol")}
              value={scopeFilter}
              onChange={setScopeFilter}
            >
              <SelectOption value="all">{ta("logsAll")}</SelectOption>
              {scopeOptions.map((scope) => (
                <SelectOption key={scope} value={scope}>
                  {adminEnumLabel(ta, scope)}
                </SelectOption>
              ))}
            </Select>
            <Select
              id="rule-filter-category"
              label={ta("categoryLabel")}
              value={activeCategory === undefined ? "all" : categoryFilter}
              onChange={setCategoryFilter}
            >
              <SelectOption value="all">{ta("logsAll")}</SelectOption>
              {categoryOptions.map((category) => (
                <SelectOption key={category} value={`category:${category}`}>{category}</SelectOption>
              ))}
            </Select>
          </div>
          <DataTable
            columns={ruleCols}
            rows={filteredRules}
            rowKey={(r) => r.id}
            emptyMessage={ta("rulesEmpty")}
            framed={false}
            onResetFilters={resetFilters}
            hasActiveFilters={hasActiveFilters}
          />
        </div>
      </Panel>
      {batchOpen ? <RuleBatchModal
        categories={categories}
        settingsBusy={settingsBusy}
        onCreateCategory={addCategory}
        onDeleteCategory={deleteCategoryPreset}
        onClose={() => setBatchOpen(false)}
        onSaved={async (count) => {
          setBatchOpen(false);
          setMsg(ta("guardrailsBatchImported").replace("{count}", String(count)));
          await refreshRules();
        }}
      /> : null}
      <RuleFormDrawer
        open={drawerOpen}
        editing={editingRule}
        categories={categories}
        settingsBusy={settingsBusy}
        onCreateCategory={addCategory}
        onDeleteCategory={deleteCategoryPreset}
        onClose={closeDrawer}
        onSaved={handleSaved}
      />
    </>
  );
}
