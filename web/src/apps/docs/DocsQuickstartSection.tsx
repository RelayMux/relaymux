import { useMemo, useState } from "react";
import {
  Badge,
  CodeBlock,
  Panel,
  PanelHeader,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import type { BrandConfig } from "@/lib/brand";
import type { CatalogRow } from "./catalog";
import { ClientQuickConfig } from "./ClientQuickConfig";
import { DocsLatencyTester } from "./DocsLatencyTester";
import { DocsOnboarding } from "./DocsOnboarding";
import type { DocsGatewayEndpoint } from "./m6-types";
import { buildProtocolMatrix, PROTOCOL_TABS, type ProtocolId } from "./protocols";

const DISCOVERY_PATHS = [
  { path: "GET /llms.txt", labelKey: "docs.discoveryMarkdown", href: "/llms.txt" },
  { path: "GET /openapi.json", labelKey: "docs.openApi", href: "/openapi.json" },
  { path: "GET /api/v1/public/models", labelKey: "docs.discoveryLiveCatalog", href: "/api/v1/public/models" },
] as const;
const LANGUAGES = ["curl", "python", "typescript"] as const;

export function DocsQuickstartSection({
  brand,
  activeModel,
  defaultModelId,
  gatewayEndpoints,
  onOpenConsole,
}: {
  brand: BrandConfig;
  activeModel: CatalogRow | null;
  defaultModelId: string;
  gatewayEndpoints: DocsGatewayEndpoint[];
  onOpenConsole: () => void;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const [protocol, setProtocol] = useState<ProtocolId>("openai-chat");
  const matrix = useMemo(
    () => (activeModel ? buildProtocolMatrix(brand.apiBaseUrl, activeModel) : null),
    [brand.apiBaseUrl, activeModel],
  );
  const origin = typeof window !== "undefined" ? window.location.origin : "";
  const mcpSnippet = `curl -X POST ${origin}/mcp \\\n  -H "Content-Type: application/json" \\\n  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_models","arguments":{}}}'`;
  const clientModelId =
    activeModel && activeModel.modality === "LLM" ? activeModel.id : defaultModelId;

  return (
    <div className="min-w-0 space-y-6">
      <DocsOnboarding onOpenConsole={onOpenConsole} />

      <ClientQuickConfig
        baseUrl={brand.apiBaseUrl}
        brandName={brand.brandName}
        modelId={clientModelId}
      />

      <div className="grid grid-cols-1 gap-6 xl:grid-cols-[minmax(0,1.45fr)_minmax(0,1fr)]">
        <Panel id="request-inspector" className="flex min-w-0 flex-col">
          <PanelHeader
            title={
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-[16px] font-semibold text-primary">{t("docs.requestInspector")}</h2>
                {activeModel ? (
                  <Badge tone="accent" className="text-[12px] tabular-mono">
                    {activeModel.id}
                  </Badge>
                ) : null}
              </div>
            }
            subtitle={t("docs.quickstartSubtitle")}
          />

          {activeModel && matrix ? (
            <div className="space-y-6 p-5">
              <div>
                <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-tertiary">
                  {t("docs.protocolLabel")}
                </div>
                <Tabs value={protocol} onValueChange={(value) => setProtocol(value as ProtocolId)}>
                  <TabsList className="mt-2 flex h-auto flex-wrap justify-start gap-1">
                    {PROTOCOL_TABS.map((tab) => (
                      <TabsTrigger key={tab.id} value={tab.id}>
                        {t(tab.labelKey)}
                      </TabsTrigger>
                    ))}
                  </TabsList>
                  <TabsContent key={protocol} value={protocol}>
                    <Tabs defaultValue="curl">
                      <TabsList>
                        <TabsTrigger value="curl">cURL</TabsTrigger>
                        <TabsTrigger value="python">Python</TabsTrigger>
                        <TabsTrigger value="typescript">TypeScript</TabsTrigger>
                      </TabsList>
                      {LANGUAGES.map((lang) => (
                        <TabsContent key={lang} value={lang}>
                          <CodeBlock
                            code={matrix[protocol][lang]}
                            copyLabel={t("common.copy")}
                            copiedLabel={t("common.copied")}
                          />
                        </TabsContent>
                      ))}
                    </Tabs>
                  </TabsContent>
                </Tabs>
              </div>

              <div>
                <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-tertiary">
                  {t("docs.parameterReference")}
                </div>
                <div className="mt-2 divide-y divide-hairline border-y border-hairline">
                  {activeModel.params.map((param) => (
                    <div key={param.name} className="flex flex-wrap items-baseline justify-between gap-2 py-2.5 text-[14px]">
                      <div className="flex items-center gap-2">
                        <span className="font-medium text-primary tabular-mono">{param.name}</span>
                        <span className="text-[12px] text-tertiary tabular-mono">{param.type}</span>
                      </div>
                      <span className="text-secondary">{tx(param.descKey)}</span>
                    </div>
                  ))}
                </div>
              </div>

              <div id="async-lifecycle">
                <div className="text-[14px] font-medium text-primary">{t("docs.asyncLifecycle")}</div>
                <div className="mt-2 flex flex-wrap items-center gap-1.5 text-[12px]">
                  <Badge className="text-[12px]">queued</Badge>
                  <span className="text-tertiary">-&gt;</span>
                  <Badge className="text-[12px]">submitting</Badge>
                  <span className="text-tertiary">-&gt;</span>
                  <Badge tone="accent" className="text-[12px]">in_progress</Badge>
                  <span className="text-tertiary">-&gt;</span>
                  <Badge tone="healthy" className="text-[12px]">completed</Badge>
                  <span className="text-tertiary">|</span>
                  <Badge tone="danger" className="text-[12px]">failed</Badge>
                  <span className="text-tertiary">|</span>
                  <Badge tone="neutral" className="text-[12px]">cancelled</Badge>
                </div>
                <p className="mt-2 text-[14px] text-secondary">{t("docs.lifecycleHint")}</p>
              </div>
            </div>
          ) : (
            <div className="p-5 text-[14px] text-secondary">{t("docs.emptyCatalog")}</div>
          )}
        </Panel>

        <Panel data-testid="docs-mcp-discovery" className="flex min-w-0 flex-col p-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="min-w-0">
              <h2 className="text-[16px] font-semibold text-primary">{t("docs.discoveryTitle")}</h2>
              <p className="mt-1 text-[14px] text-secondary">{t("docs.mcpSubtitle")}</p>
            </div>
            <span className="text-[12px] text-tertiary">{t("docs.discoveryBadge")}</span>
          </div>

          <div className="mt-4 divide-y divide-hairline overflow-hidden rounded-control border border-hairline bg-canvas">
            {DISCOVERY_PATHS.map((item) => (
              <div key={item.path} className="flex items-center justify-between gap-3 px-4 py-3 text-[14px]">
                <div className="min-w-0 truncate">
                  <span className="font-medium text-primary tabular-mono">{item.path}</span>
                  <span className="ml-2 text-tertiary">{t(item.labelKey)}</span>
                </div>
                <a
                  href={item.href}
                  target="_blank"
                  rel="noreferrer"
                  className="shrink-0 font-medium text-secondary hover:text-primary"
                  aria-label={`${t("docs.open")} ${item.path}`}
                >
                  {t("docs.open")}
                </a>
              </div>
            ))}
            <div className="flex items-center justify-between gap-3 px-4 py-3 text-[14px]">
              <div className="min-w-0 truncate">
                <span className="font-medium text-primary tabular-mono">POST /mcp</span>
                <span className="ml-2 text-tertiary">{t("docs.mcpTitle")}</span>
              </div>
              <Badge tone="accent" className="text-[12px]">JSON-RPC 2.0</Badge>
            </div>
          </div>

          <div className="mt-4">
            <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-tertiary">
              {t("docs.mcpSampleLabel")}
            </div>
            <div className="mt-2">
              <CodeBlock
                code={mcpSnippet}
                copyLabel={t("common.copy")}
                copiedLabel={t("common.copied")}
              />
            </div>
          </div>
        </Panel>
      </div>

      <DocsLatencyTester baseUrl={brand.apiBaseUrl} endpoints={gatewayEndpoints} />
    </div>
  );
}
