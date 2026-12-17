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
import type { BrandConfig } from "@/lib/brand";
import type { CatalogRow } from "./catalog";
import { buildProtocolMatrix, PROTOCOL_TABS, type ProtocolId } from "./protocols";

const DISCOVERY_PATHS = [
  { path: "GET /llms.txt", label: "Markdown Spec", href: "/llms.txt" },
  { path: "GET /openapi.json", label: "OpenAPI 3.1", href: "/openapi.json" },
  { path: "GET /api/v1/public/models", label: "Live Retail Catalog", href: "/api/v1/public/models" },
];
const LANGUAGES = ["curl", "python", "typescript"] as const;

export function DocsQuickstartSection({
  brand,
  activeModel,
}: {
  brand: BrandConfig;
  activeModel: CatalogRow | null;
}) {
  const { t } = useI18n();
  const [protocol, setProtocol] = useState<ProtocolId>("openai-chat");
  const matrix = useMemo(
    () => (activeModel ? buildProtocolMatrix(brand.apiBaseUrl, activeModel) : null),
    [brand.apiBaseUrl, activeModel],
  );
  const origin = typeof window !== "undefined" ? window.location.origin : "";
  const mcpSnippet = `curl -X POST ${origin}/mcp \\\n  -H "Content-Type: application/json" \\\n  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_models","arguments":{}}}'`;

  return (
    <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.45fr)_minmax(0,1fr)]">
      <Panel id="request-inspector" className="flex min-w-0 flex-col">
        <PanelHeader
          title={
            <div className="flex flex-wrap items-center gap-2">
              <span>{t("docs.requestInspector")}</span>
              {activeModel ? (
                <Badge tone="accent" className="tabular-mono">
                  {activeModel.id}
                </Badge>
              ) : null}
            </div>
          }
          subtitle={t("docs.quickstartSubtitle")}
        />

        {activeModel && matrix ? (
          <div className="space-y-5 p-4">
            <div>
              <div className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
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
              <div className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                {t("docs.parameterReference")}
              </div>
              <div className="mt-2 divide-y divide-hairline border-t border-b border-hairline">
                {activeModel.params.map((param) => (
                  <div key={param.name} className="flex flex-wrap items-baseline justify-between gap-2 py-2 text-[12px]">
                    <div className="flex items-center gap-2 tabular-mono">
                      <span className="font-medium text-primary">{param.name}</span>
                      <span className="text-tertiary">{param.type}</span>
                    </div>
                    <span className="text-secondary">{param.desc}</span>
                  </div>
                ))}
              </div>
            </div>

            <div id="async-lifecycle">
              <div className="text-[12px] font-medium text-secondary">{t("docs.asyncLifecycle")}</div>
              <div className="mt-2 flex flex-wrap items-center gap-1.5 text-[12px] tabular-mono">
                <Badge>queued</Badge>
                <span className="text-tertiary">-&gt;</span>
                <Badge>submitting</Badge>
                <span className="text-tertiary">-&gt;</span>
                <Badge tone="accent">in_progress</Badge>
                <span className="text-tertiary">-&gt;</span>
                <Badge tone="healthy">completed</Badge>
                <span className="text-tertiary">|</span>
                <Badge tone="danger">failed</Badge>
                <span className="text-tertiary">|</span>
                <Badge tone="neutral">cancelled</Badge>
              </div>
              <p className="mt-1.5 text-[11px] text-secondary">{t("docs.lifecycleHint")}</p>
            </div>
          </div>
        ) : (
          <div className="p-5 text-[13px] text-secondary">{t("docs.emptyCatalog")}</div>
        )}
      </Panel>

      <Panel data-testid="docs-mcp-discovery" className="flex min-w-0 flex-col p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="text-[14px] font-medium text-primary">{t("docs.discoveryTitle")}</h2>
            <p className="mt-0.5 text-[12px] text-secondary">{t("docs.mcpSubtitle")}</p>
          </div>
          <span className="text-[11px] text-tertiary tabular-mono">{t("docs.discoveryBadge")}</span>
        </div>

        <div className="mt-3 divide-y divide-hairline overflow-hidden rounded-control border border-hairline bg-canvas">
          {DISCOVERY_PATHS.map((item) => (
            <div key={item.path} className="flex items-center justify-between gap-2 px-3 py-2 text-[12px]">
              <div className="min-w-0 truncate">
                <span className="font-medium text-primary tabular-mono">{item.path}</span>
                <span className="ml-2 text-tertiary">{item.label}</span>
              </div>
              <a
                href={item.href}
                target="_blank"
                rel="noreferrer"
                className="shrink-0 text-tertiary hover:text-primary"
                aria-label={`Open ${item.path}`}
              >
                {t("docs.open")}
              </a>
            </div>
          ))}
          <div className="flex items-center justify-between gap-2 px-3 py-2 text-[12px]">
            <div className="min-w-0 truncate">
              <span className="font-medium text-primary tabular-mono">POST /mcp</span>
              <span className="ml-2 text-tertiary">{t("docs.mcpTitle")}</span>
            </div>
            <Badge tone="accent">JSON-RPC 2.0</Badge>
          </div>
        </div>

        <div className="mt-4">
          <div className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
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
  );
}
