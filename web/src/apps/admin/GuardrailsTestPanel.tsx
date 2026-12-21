import { type FormEvent, useState } from "react";
import { Badge, Button, Panel, PanelHeader } from "@/components/ui";
import { Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import type { AdminGuardrailEndpoint, AdminModerationTestResult } from "./types";

export function GuardrailsTestPanel({
  endpoints, hasLegacyEndpoint, onTested,
}: {
  endpoints: AdminGuardrailEndpoint[];
  hasLegacyEndpoint: boolean;
  onTested: () => Promise<void>;
}) {
  const ta = useAdminText();
  const [stage, setStage] = useState("pre");
  const [text, setText] = useState("");
  const [images, setImages] = useState("");
  const [target, setTarget] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<AdminModerationTestResult | null>(null);
  const legacy = endpoints.length === 0 && hasLegacyEndpoint;
  const currentTarget = endpoints.some((ep) => ep.id === target) || (legacy && target === "legacy-default") ? target : "";

  async function runTest(event: FormEvent) {
    event.preventDefault();
    if (busy || (!text.trim() && !images.trim())) return;
    setBusy(true);
    setError("");
    setResult(null);
    try {
      const response = await apiRequest<AdminModerationTestResult>("/api/v1/admin/guardrails/test", {
        method: "POST",
        body: {
          stage,
          text,
          images: images.split(/\r?\n/).map((line) => line.trim()).filter(Boolean),
          ...(currentTarget ? { endpoint_id: currentTarget } : {}),
        },
      });
      setResult(response);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : ta("guardrailsTestFailed"));
    } finally {
      setBusy(false);
      void onTested();
    }
  }

  return (
    <Panel>
      <PanelHeader title={ta("guardrailsTestTitle")} />
      <form onSubmit={runTest} className="space-y-4 p-4 md:p-5">
        <p className="text-[13px] text-arco-text-2">{ta("guardrailsTestSavedSettings")}</p>
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <TextArea id="guardrails-test-text" label={ta("guardrailsTestText")} rows={3} value={text} onChange={(e) => setText(e.target.value)} />
          <TextArea id="guardrails-test-images" label={ta("guardrailsTestImages")} rows={3} value={images} onChange={(e) => setImages(e.target.value)} />
        </div>
        <div className="grid grid-cols-1 items-end gap-3 sm:grid-cols-2 xl:grid-cols-[1fr_1fr_auto]">
          <Select id="guardrails-test-stage" label={ta("guardrailsExternalStage")} value={stage} onChange={setStage}>
            <SelectOption value="pre">{ta("ruleScopePre")}</SelectOption>
            <SelectOption value="post">{ta("ruleScopePost")}</SelectOption>
          </Select>
          <Select id="guardrails-test-endpoint" label={ta("guardrailsTestEndpoint")} value={currentTarget} onChange={setTarget}>
            <SelectOption value="">{ta("guardrailsTestUsePool")}</SelectOption>
            {legacy ? <SelectOption value="legacy-default">{ta("guardrailsLegacyEndpointName")}</SelectOption> : null}
            {endpoints.map((ep) => (
              <SelectOption key={ep.id} value={ep.id}>
                {ep.enabled ? ep.name : `${ep.name} (${ta("disabledLabel")})`}
              </SelectOption>
            ))}
          </Select>
          <Button type="submit" variant="primary" loading={busy} disabled={busy || (!text.trim() && !images.trim())}>
            {ta("guardrailsRunTest")}
          </Button>
        </div>
        {error ? <p role="alert" className="text-[13px] text-arco-danger-6">{error}</p> : null}
        {result ? (
          <div aria-live="polite" className="space-y-2" data-testid="guardrails-test-result">
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={result.verdict === "blocked" ? "danger" : result.verdict === "shadow" ? "warning" : "healthy"}>
                {ta(result.verdict === "blocked" ? "guardrailsTestBlocked" : result.verdict === "shadow" ? "ruleActionShadow" : "guardrailsTestAllowed")}
              </Badge>
              <Badge>{adminEnumLabel(ta, result.source)}</Badge>
              {result.endpoint_name ? <Badge tone="accent">{result.endpoint_name}</Badge> : null}
              {result.category ? <Badge>{result.category}</Badge> : null}
              {result.cache_hit ? <Badge>{ta("guardrailsTestCacheHit")}</Badge> : null}
              <span className="tabular-mono text-[13px]">{result.latency_ms.toFixed(2)} ms</span>
            </div>
            {result.reason ? <p className="break-words text-[13px] text-arco-text-2">{result.reason}</p> : null}
          </div>
        ) : null}
      </form>
    </Panel>
  );
}
