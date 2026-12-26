import { Badge, Button, ClientProductIcon, ModelVendorIcon, Tabs, TabsContent, TabsList, TabsTrigger, Panel, CodeBlock } from "@/components/ui";
import { Check, Copy } from "lucide-react";
import { useMemo, useState } from "react";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import type { BrandConfig } from "@/lib/brand";
import type { CatalogRow } from "./catalog";
import { ClientQuickConfig } from "./ClientQuickConfig";
import { DocsOperationExamples } from "./DocsOperationExamples";
import { DocsOnboarding } from "./DocsOnboarding";
import { useCopyFeedback } from "./m6-copy";
import type { ClientTemplateId } from "./m6-clients";
import { buildProtocolMatrix, PROTOCOL_TABS, type ProtocolId } from "./protocols";

const DISCOVERY_PATHS = [
  { path: "GET /llms.txt", labelKey: "docs.discoveryMarkdown", href: "/llms.txt" },
  { path: "GET /openapi.json", labelKey: "docs.openApi", href: "/openapi.json" },
  {
    path: "GET /api/v1/public/models",
    labelKey: "docs.discoveryLiveCatalog",
    href: "/api/v1/public/models",
  },
] as const;
const LANGUAGES = ["curl", "python", "typescript"] as const;

export function DocsQuickstartSection({
  brand,
  activeModel,
  defaultModelId,
  client,
  operation,
  onClientChange,
}: {
  brand: BrandConfig;
  activeModel: CatalogRow | null;
  defaultModelId: string;
  client: string | null;
  operation: string | null;
  onClientChange: (client: ClientTemplateId) => void;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const { copiedKey, copyText } = useCopyFeedback();
  const [protocol, setProtocol] = useState<ProtocolId>("openai-chat");
  const referenceProtocol = activeModel && activeModel.modality !== "LLM" ? "multimodal" : protocol;
  const matrix = useMemo(
    () => (activeModel ? buildProtocolMatrix(brand.apiBaseUrl, activeModel) : null),
    [brand.apiBaseUrl, activeModel],
  );
  const origin = typeof window !== "undefined" ? window.location.origin : "";
  const mcpSnippet = `curl -X POST ${origin}/mcp \\\n  -H "Content-Type: application/json" \\\n  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_models","arguments":{}}}'`;
  const clientModelId =
    activeModel && activeModel.modality === "LLM" ? activeModel.id : defaultModelId;

  return (
    <div className="min-w-0 space-y-4 md:space-y-6">
      <DocsOnboarding />
      <DocsOperationExamples key={operation ?? ""} baseUrl={brand.apiBaseUrl} activeModel={activeModel} operation={operation} />

      <div className="grid min-w-0 gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <div className="min-w-0">
          <Panel id="request-inspector" className="h-full">
            <div className="border-b border-border px-4 py-4 md:px-5">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-base font-semibold text-fg">
                  {t("docs.requestInspector")}
                </h2>
                {activeModel ? (
                  <span className="inline-flex items-center gap-1.5">
                    <ModelVendorIcon modelId={activeModel.id} series={activeModel.catalog.series} displayName={activeModel.displayName} size="sm" />
                    <Badge tone="accent" className="text-[12px] tabular-mono">
                      {activeModel.id}
                    </Badge>
                  </span>
                ) : null}
              </div>
              <span className="text-fg-2 text-[13px]">
                {t("docs.quickstartSubtitle")}
              </span>
            </div>

            {activeModel && matrix ? (
              <div className="space-y-5 p-4 md:p-5">
                <div>
                  <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-fg-3">
                    {t("docs.protocolLabel")}
                  </div>
                  <Tabs
                    value={referenceProtocol}
                    onValueChange={(value) => setProtocol(value as ProtocolId)}
                  >
                    <TabsList>
                      {PROTOCOL_TABS.filter((tab) => activeModel.modality === "LLM" ? tab.id !== "multimodal" : tab.id === "multimodal").map((tab) => (
                        <TabsTrigger key={tab.id} value={tab.id}>
                          {t(tab.labelKey)}
                        </TabsTrigger>
                      ))}
                    </TabsList>
                    <TabsContent key={referenceProtocol} value={referenceProtocol}>
                      <Tabs defaultValue="curl">
                        <TabsList>
                          <TabsTrigger value="curl">cURL</TabsTrigger>
                          <TabsTrigger value="python">Python</TabsTrigger>
                          <TabsTrigger value="typescript">TypeScript</TabsTrigger>
                        </TabsList>
                        {LANGUAGES.map((lang) => (
                          <TabsContent key={lang} value={lang}>
                            <CodeBlock
                              code={matrix[referenceProtocol][lang]}
                              copyLabel={t("common.copy")}
                              copiedLabel={t("common.copied")}
                              copyFailedLabel={t("common.copyFailed")}
                            />
                          </TabsContent>
                        ))}
                      </Tabs>
                    </TabsContent>
                  </Tabs>
                </div>

                <div>
                  <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-fg-3">
                    {t("docs.parameterReference")}
                  </div>
                  <div className="mt-2 divide-y divide-border border-y border-border">
                    {activeModel.params.map((param) => (
                      <div
                        key={param.name}
                        className="flex flex-wrap items-baseline justify-between gap-2 py-2.5 text-[14px]"
                      >
                        <div className="flex items-center gap-2">
                          <span className="font-medium text-fg tabular-mono">
                            {param.name}
                          </span>
                          <span className="text-[12px] text-fg-3 tabular-mono">
                            {param.type}
                          </span>
                        </div>
                        <span className="text-fg-2">{tx(param.descKey)}</span>
                      </div>
                    ))}
                  </div>
                </div>

                <div id="async-lifecycle">
                  <div className="text-[14px] font-medium text-fg">
                    {t("docs.asyncLifecycle")}
                  </div>
                  <div className="mt-2 flex flex-wrap items-center gap-1.5 text-[12px]">
                    <Badge className="text-[12px]">queued</Badge>
                    <span className="text-fg-3">-&gt;</span>
                    <Badge className="text-[12px]">submitting</Badge>
                    <span className="text-fg-3">-&gt;</span>
                    <Badge tone="accent" className="text-[12px]">
                      in_progress
                    </Badge>
                    <span className="text-fg-3">-&gt;</span>
                    <Badge tone="healthy" className="text-[12px]">
                      completed
                    </Badge>
                    <span className="text-fg-3">|</span>
                    <Badge tone="danger" className="text-[12px]">
                      failed
                    </Badge>
                    <span className="text-fg-3">|</span>
                    <Badge tone="neutral" className="text-[12px]">
                      cancelled
                    </Badge>
                  </div>
                  <p className="m-0 mt-2 text-[14px] text-fg-2">
                    {t("docs.lifecycleHint")}
                  </p>
                </div>
              </div>
            ) : (
              <div className="p-4 text-[14px] text-fg-2 md:p-5">
                {t("docs.emptyCatalog")}
              </div>
            )}
          </Panel>
        </div>

        <div className="min-w-0">
          <Panel bodyPadding="default"
            id="mcp"
            data-testid="docs-mcp-discovery"
            bodyStyle={{ padding: 0 }}
            className="h-full"
          >
            <div className="flex flex-wrap items-start justify-between gap-2 border-b border-border px-4 py-4 md:px-5">
              <div className="min-w-0">
                <h2 className="text-base font-semibold text-fg">
                  {t("docs.discoveryTitle")}
                </h2>
                <span className="text-fg-2 text-[13px]">
                  {t("docs.mcpSubtitle")}
                </span>
              </div>
              <Badge tone="neutral" className="text-[12px]">
                {t("docs.discoveryBadge")}
              </Badge>
            </div>

            <div className="space-y-4 p-4 md:p-5">
              <div className="space-y-2 rounded-md bg-surface p-3">
                <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-fg-3">
                  {t("docs.baseUrl")}
                </div>
                <code className="block w-full break-all rounded-md border border-border bg-card px-2.5 py-1.5 text-[12px] text-fg tabular-mono">
                  {brand.apiBaseUrl}
                </code>
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    size="sm"
                    variant="secondary"
                    onClick={() => void copyText("baseUrl", brand.apiBaseUrl)}
                    aria-label={t("docs.copyBaseUrl")}
                    data-testid="docs-copy-base-url"
                  >
                    {copiedKey === "baseUrl" ? (
                      <Check className="h-3.5 w-3.5 text-positive-fg" />
                    ) : (
                      <Copy className="h-3.5 w-3.5" />
                    )}
                    <span>
                      {copiedKey === "baseUrl" ? t("common.copied") : t("common.copy")}
                    </span>
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() =>
                      void copyText("llms", `${window.location.origin}/llms.txt`)
                    }
                  >
                    {copiedKey === "llms" ? (
                      <Check className="h-3.5 w-3.5 text-positive-fg" />
                    ) : (
                      <Copy className="h-3.5 w-3.5" />
                    )}
                    <span>
                      {copiedKey === "llms" ? t("common.copied") : t("docs.copyLlms")}
                    </span>
                  </Button>
                </div>
              </div>

              <div className="divide-y divide-border overflow-hidden rounded-md bg-surface">
                {DISCOVERY_PATHS.map((item) => (
                  <div
                    key={item.path}
                    className="flex items-center justify-between gap-3 px-4 py-3"
                  >
                    <div className="min-w-0">
                      <div className="break-all text-[12px] font-medium text-fg tabular-mono">
                        {item.path}
                      </div>
                      <div className="mt-0.5 text-[12px] text-fg-3">
                        {t(item.labelKey)}
                      </div>
                    </div>
                    <a
                      href={item.href}
                      target="_blank"
                      rel="noreferrer"
                      className="inline-flex h-8 shrink-0 items-center rounded-md px-2 text-[12px] font-medium text-primary hover:bg-hover hover:text-primary"
                      aria-label={`${t("docs.open")} ${item.path}`}
                    >
                      {t("docs.open")}
                    </a>
                  </div>
                ))}
                <div className="flex items-center justify-between gap-3 px-4 py-3">
                  <div className="flex min-w-0 items-center gap-2.5">
                    <ClientProductIcon clientId="mcp" size="sm" />
                    <div className="min-w-0">
                      <div className="text-[12px] font-medium text-fg tabular-mono">
                        POST /mcp
                      </div>
                      <div className="mt-0.5 text-[12px] text-fg-3">
                        {t("docs.mcpTitle")}
                      </div>
                    </div>
                  </div>
                  <Badge tone="accent" className="shrink-0 text-[12px]">
                    JSON-RPC 2.0
                  </Badge>
                </div>
              </div>

              <div>
                <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-fg-3">
                  {t("docs.mcpSampleLabel")}
                </div>
                <div className="mt-2">
                  <CodeBlock
                    code={mcpSnippet}
                    copyLabel={t("common.copy")}
                    copiedLabel={t("common.copied")}
                    copyFailedLabel={t("common.copyFailed")}
                  />
                </div>
              </div>
            </div>
          </Panel>
        </div>
      </div>

      <ClientQuickConfig
        baseUrl={brand.apiBaseUrl}
        brandName={brand.brandName}
        modelId={clientModelId}
        client={client}
        onClientChange={onClientChange}
      />
    </div>
  );
}
