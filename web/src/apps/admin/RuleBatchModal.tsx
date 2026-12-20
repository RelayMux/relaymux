import { type FormEvent, useState } from "react";
import { Button, Input, Modal } from "@/components/ui";
import { Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminText } from "./i18n";

export function RuleBatchModal({ onClose, onSaved }: { onClose: () => void; onSaved: (count: number) => Promise<void> }) {
  const ta = useAdminText();
  const [keywords, setKeywords] = useState("");
  const [category, setCategory] = useState("");
  const [scope, setScope] = useState("both");
  const [action, setAction] = useState("enforce");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function importRules(event: FormEvent) {
    event.preventDefault();
    if (busy || !keywords.trim()) return;
    setBusy(true);
    setError("");
    try {
      const result = await apiRequest<{ created_count: number }>("/api/v1/admin/guardrails/rules/batch", {
        method: "POST",
        body: { keywords, scope, action, category },
      });
      await onSaved(result.created_count);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : ta("ruleSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open
      onOpenChange={(open) => { if (!open && !busy) onClose(); }}
      title={ta("guardrailsBatchTitle")}
      footer={<>
        <Button variant="ghost" disabled={busy} onClick={onClose}>{ta("cancel")}</Button>
        <Button type="submit" form="guardrails-keyword-import" variant="primary" loading={busy} disabled={busy || !keywords.trim()}>
          {ta("guardrailsBatchSubmit")}
        </Button>
      </>}
    >
      <form id="guardrails-keyword-import" onSubmit={importRules} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <div className="sm:col-span-2">
          <TextArea id="guardrails-batch-keywords" label={ta("guardrailsBatchLines")} rows={5} value={keywords} onChange={(e) => setKeywords(e.target.value)} required />
        </div>
        <Input id="guardrails-batch-category" label={ta("categoryLabel")} value={category} onChange={(e) => setCategory(e.target.value)} containerClassName="sm:col-span-2" />
        <Select id="guardrails-batch-scope" label={ta("scopeCol")} value={scope} onChange={setScope}>
          <SelectOption value="both">{ta("ruleScopeBoth")}</SelectOption>
          <SelectOption value="pre">{ta("ruleScopePre")}</SelectOption>
          <SelectOption value="post">{ta("ruleScopePost")}</SelectOption>
        </Select>
        <Select id="guardrails-batch-action" label={ta("actionCol")} value={action} onChange={setAction}>
          <SelectOption value="enforce">{ta("ruleActionEnforce")}</SelectOption>
          <SelectOption value="shadow">{ta("ruleActionShadow")}</SelectOption>
        </Select>
        {error ? <p role="alert" className="text-[13px] text-arco-danger-6 sm:col-span-2">{error}</p> : null}
      </form>
    </Modal>
  );
}
