import { Check, Contrast, Copy, ExternalLink } from "lucide-react";
import { useMemo, useState } from "react";
import {
  Badge,
  Button,
  CodeBlock,
  DataTable,
  FilterBar,
  Panel,
  PanelHeader,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";
import { useTheme } from "@/lib/theme";

interface CatalogModel {
  id: string;
  modality: "LLM" | "Image" | "Video" | "Audio";
  endpoint: string;
  priceLabel: string;
  capabilities: string[];
  params: Array<{ name: string; type: string; desc: string }>;
}

const CATALOG_MODELS: CatalogModel[] = [
  {
    id: "claude-sonnet-4-6",
    modality: "LLM",
    endpoint: "POST /v1/messages",
    priceLabel: "¥12 / ¥60 per 1M",
    capabilities: ["Streaming", "Prompt Cache", "Tools"],
    params: [
      { name: "model", type: "string", desc: "Target model identifier from catalog" },
      { name: "messages", type: "array", desc: "Ordered role/content conversation turns" },
      { name: "stream", type: "boolean", desc: "Enable Server-Sent Events token streaming" },
      { name: "max_tokens", type: "integer", desc: "Upper bound on generated output tokens" },
    ],
  },
  {
    id: "gpt-5.2",
    modality: "LLM",
    endpoint: "POST /v1/responses",
    priceLabel: "¥10 / ¥40 per 1M",
    capabilities: ["Streaming", "Vision", "Tools"],
    params: [
      { name: "model", type: "string", desc: "Target model identifier from catalog" },
      { name: "input", type: "array", desc: "Text or multimodal input items" },
      { name: "stream", type: "boolean", desc: "Stream incremental response events" },
      { name: "max_output_tokens", type: "integer", desc: "Output token cap" },
    ],
  },
  {
    id: "gemini-2.5-pro",
    modality: "LLM",
    endpoint: "POST /v1beta/models",
    priceLabel: "¥9 / ¥36 per 1M",
    capabilities: ["Streaming", "Long Context", "Reasoning"],
    params: [
      { name: "model", type: "string", desc: "Target Gemini catalog model" },
      { name: "contents", type: "array", desc: "Structured multi-turn content parts" },
      { name: "generationConfig", type: "object", desc: "Temperature and token ceiling" },
    ],
  },
  {
    id: "flux-kontext-pro",
    modality: "Image",
    endpoint: "POST /v1/images/generations",
    priceLabel: "¥0.28 / image",
    capabilities: ["Sync", "Edit", "Aspect Control"],
    params: [
      { name: "model", type: "string", desc: "Image synthesis model identifier" },
      { name: "prompt", type: "string", desc: "Detailed scene or edit instructions" },
      { name: "size", type: "string", desc: "Output resolution (e.g. 1024x1024)" },
    ],
  },
  {
    id: "kling-v2-master",
    modality: "Video",
    endpoint: "POST /v1/videos",
    priceLabel: "¥1.80 / 5s clip",
    capabilities: ["Async", "Webhook", "1080p"],
    params: [
      { name: "model", type: "string", desc: "Video generation model identifier" },
      { name: "prompt", type: "string", desc: "Motion and framing description" },
      { name: "duration_sec", type: "integer", desc: "Clip duration in seconds (5 or 10)" },
      { name: "webhook_url", type: "string", desc: "HTTPS callback for terminal state" },
    ],
  },
  {
    id: "whisper-v3-turbo",
    modality: "Audio",
    endpoint: "POST /v1/audio/transcriptions",
    priceLabel: "¥0.04 / min",
    capabilities: ["Sync", "Multilingual", "Timestamps"],
    params: [
      { name: "model", type: "string", desc: "Speech recognition model identifier" },
      { name: "file", type: "binary", desc: "Audio file upload (mp3/wav/m4a)" },
      { name: "response_format", type: "string", desc: "json, verbose_json, or srt" },
    ],
  },
];

function buildSnippets(baseUrl: string, model: CatalogModel) {
  const path = model.endpoint.replace(/^POST\s+/, "").replace(/^\/v1/, "");
  const fullUrl = `${baseUrl}${path}`;

  const curl =
    model.modality === "LLM"
      ? `curl ${fullUrl} \\\n  -H "Authorization: Bearer $GATEWAY_API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{\n    "model": "${model.id}",\n    "max_tokens": 1024,\n    "stream": true,\n    "messages": [\n      {"role": "user", "content": "Summarize API response latency."}\n    ]\n  }'`
      : `curl ${fullUrl} \\\n  -H "Authorization: Bearer $GATEWAY_API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{\n    "model": "${model.id}",\n    "prompt": "Minimal architectural wireframe diagram"\n  }'`;

  const python = `import requests\n\nresp = requests.post(\n    "${fullUrl}",\n    headers={"Authorization": "Bearer " + API_KEY},\n    json={"model": "${model.id}", "stream": False},\n    timeout=30,\n)\nprint(resp.json())`;

  const typescript = `const res = await fetch("${fullUrl}", {\n  method: "POST",\n  headers: {\n    Authorization: \`Bearer \${process.env.GATEWAY_API_KEY}\`,\n    "Content-Type": "application/json",\n  },\n  body: JSON.stringify({ model: "${model.id}" }),\n});\nconst data = await res.json();`;

  return { curl, python, typescript };
}

export default function DocsApp({
  brand,
  onNavigate,
}: {
  brand: BrandConfig;
  onNavigate: (path: string) => void;
}) {
  const { toggleTheme } = useTheme();
  const { locale, toggleLocale, t } = useI18n();
  const [modality, setModality] = useState<string>("all");
  const [query, setQuery] = useState("");
  const [selectedId, setSelectedId] = useState(CATALOG_MODELS[0].id);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return CATALOG_MODELS.filter((m) => {
      const matchModality = modality === "all" || m.modality === modality;
      const matchQuery =
        !q ||
        m.id.toLowerCase().includes(q) ||
        m.endpoint.toLowerCase().includes(q) ||
        m.capabilities.some((c) => c.toLowerCase().includes(q));
      return matchModality && matchQuery;
    });
  }, [modality, query]);

  const activeModel =
    CATALOG_MODELS.find((m) => m.id === selectedId) ?? filtered[0] ?? CATALOG_MODELS[0];

  const snippets = useMemo(
    () => buildSnippets(brand.apiBaseUrl, activeModel),
    [brand.apiBaseUrl, activeModel],
  );

  async function copyText(key: string, value: string) {
    try {
      await navigator.clipboard.writeText(value);
    } catch {
      // Clipboard API may be blocked in non-HTTPS test environments.
    }
    setCopiedKey(key);
    window.setTimeout(() => setCopiedKey(null), 1500);
  }

  const columns: ColumnDef<CatalogModel>[] = [
    {
      key: "id",
      header: "Model ID",
      mono: true,
      cell: (row) => <span className="font-medium text-primary">{row.id}</span>,
    },
    {
      key: "modality",
      header: "Modality",
      cell: (row) => <Badge>{row.modality}</Badge>,
    },
    {
      key: "endpoint",
      header: "Endpoint",
      mono: true,
      cell: (row) => <span className="text-[12px] text-secondary">{row.endpoint}</span>,
    },
    {
      key: "price",
      header: "Price (CNY / Credits)",
      mono: true,
      align: "right",
      cell: (row) => <span className="whitespace-nowrap">{row.priceLabel}</span>,
    },
    {
      key: "capabilities",
      header: "Capabilities",
      cell: (row) => (
        <div className="flex flex-wrap gap-1">
          {row.capabilities.map((cap) => (
            <Badge key={cap} tone="neutral">
              {cap}
            </Badge>
          ))}
        </div>
      ),
    },
  ];

  return (
    <div className="min-h-screen w-full bg-canvas text-primary">
      <header className="sticky top-0 z-20 border-b border-hairline bg-panel">
        <div className="mx-auto flex h-12 max-w-[1400px] items-center justify-between gap-3 px-4 md:px-6">
          <div className="flex min-w-0 items-center gap-6">
            <a
              href="/docs"
              onClick={(e) => {
                e.preventDefault();
                onNavigate("/docs");
              }}
              className="flex shrink-0 items-center gap-2 text-[14px] font-semibold tracking-[-0.01em] text-primary"
            >
              <span className="flex h-6 w-6 items-center justify-center rounded-control border border-accent-border bg-accent-subtle text-[11px] font-semibold text-accent tabular-mono">
                {brand.brandName.slice(0, 2).toUpperCase()}
              </span>
              <span className="truncate">{brand.brandName}</span>
            </a>

            <nav className="hidden items-center gap-5 text-[13px] md:flex" aria-label="Documentation sections">
              <span className="border-b-2 border-accent py-3.5 font-medium text-primary">
                Models
              </span>
              <a href="#request-inspector" className="text-secondary hover:text-primary">
                Quickstart
              </a>
              <a href="#async-lifecycle" className="text-secondary hover:text-primary">
                Multimodal Async
              </a>
              <a href="#catalog-table" className="text-secondary hover:text-primary">
                Pricing
              </a>
            </nav>
          </div>

          <div className="flex shrink-0 items-center gap-1.5">
            <Button
              size="sm"
              variant="secondary"
              className="hidden sm:inline-flex"
              onClick={() => copyText("llms", `${window.location.origin}/llms.txt`)}
            >
              {copiedKey === "llms" ? (
                <Check className="h-3.5 w-3.5 text-healthy" />
              ) : (
                <Copy className="h-3.5 w-3.5" />
              )}
              <span>{copiedKey === "llms" ? t("common.copied") : t("docs.copyLlms")}</span>
            </Button>
            <Button
              size="sm"
              variant="ghost"
              className="hidden md:inline-flex"
              asChild
            >
              <a href="/openapi.json" target="_blank" rel="noreferrer">
                {t("docs.openApi")}
              </a>
            </Button>
            <Button
              size="sm"
              variant="ghost"
              onClick={toggleLocale}
              aria-label={t("common.toggleLanguage")}
              className="tabular-mono"
            >
              {locale === "en" ? "EN" : "ZH"}
            </Button>
            <Button
              size="icon"
              variant="secondary"
              onClick={toggleTheme}
              aria-label={t("common.toggleTheme")}
              data-testid="theme-toggle"
            >
              <Contrast className="h-4 w-4" />
            </Button>
            <Button
              size="default"
              variant="primary"
              onClick={() => onNavigate("/portal")}
            >
              {t("common.openConsole")}
            </Button>
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-[1400px] space-y-5 px-4 py-6 md:px-6">
        {/* Hero + AI Agent Discovery */}
        <Panel className="grid grid-cols-1 divide-y divide-hairline overflow-hidden lg:grid-cols-[minmax(0,1fr)_360px] lg:divide-x lg:divide-y-0">
          <div className="flex flex-col justify-between gap-5 p-5 md:p-6">
            <div>
              <h1 className="text-[22px] font-semibold tracking-[-0.02em] text-primary">
                {t("docs.title")}
              </h1>
              <p className="mt-1.5 max-w-2xl text-[14px] text-secondary">
                {brand.description}
              </p>
            </div>

            <div className="flex flex-wrap items-center gap-2.5">
              <span className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                {t("docs.baseUrl")}
              </span>
              <div className="inline-flex max-w-full items-center gap-2 rounded-control border border-hairline bg-elevated px-2.5 py-1.5">
                <code className="truncate text-[12px] text-primary tabular-mono">
                  {brand.apiBaseUrl}
                </code>
                <button
                  type="button"
                  onClick={() => copyText("baseUrl", brand.apiBaseUrl)}
                  aria-label="Copy Base URL"
                  className="shrink-0 text-secondary hover:text-primary cursor-pointer"
                >
                  {copiedKey === "baseUrl" ? (
                    <Check className="h-3.5 w-3.5 text-healthy" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                </button>
              </div>
            </div>
          </div>

          <div className="bg-panel p-5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[13px] font-medium text-primary">
                {t("docs.discoveryTitle")}
              </span>
              <span className="text-[11px] text-tertiary tabular-mono">
                {t("docs.discoveryBadge")}
              </span>
            </div>
            <div className="mt-3 divide-y divide-hairline overflow-hidden rounded-control border border-hairline bg-canvas">
              {[
                { path: "/llms.txt", label: "Markdown Spec", href: "/llms.txt" },
                { path: "/openapi.json", label: "OpenAPI 3.1", href: "/openapi.json" },
                { path: "/mcp", label: "Read-only Model Discovery", href: "/llms.txt" },
              ].map((item) => (
                <div
                  key={item.path}
                  className="flex items-center justify-between gap-2 px-3 py-2 text-[12px]"
                >
                  <div className="min-w-0 truncate">
                    <span className="font-medium text-primary tabular-mono">{item.path}</span>
                    <span className="ml-2 text-tertiary">{item.label}</span>
                  </div>
                  <div className="flex shrink-0 items-center gap-1.5">
                    <a
                      href={item.href}
                      target="_blank"
                      rel="noreferrer"
                      aria-label={`Open ${item.path}`}
                      className="text-tertiary hover:text-primary"
                    >
                      <ExternalLink className="h-3.5 w-3.5" />
                    </a>
                    <button
                      type="button"
                      onClick={() => copyText(item.path, `${window.location.origin}${item.path}`)}
                      aria-label={`Copy ${item.path}`}
                      className="text-tertiary hover:text-primary cursor-pointer"
                    >
                      {copiedKey === item.path ? (
                        <Check className="h-3.5 w-3.5 text-healthy" />
                      ) : (
                        <Copy className="h-3.5 w-3.5" />
                      )}
                    </button>
                  </div>
                </div>
              ))}
            </div>
          </div>
        </Panel>

        {/* Catalog Table + Request Inspector */}
        <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.45fr)_minmax(0,1fr)]">
          <div id="catalog-table" className="min-w-0 space-y-3">
            <Panel className="p-3.5">
              <FilterBar
                query={query}
                onQueryChange={setQuery}
                placeholder={t("docs.filterModels")}
                activeValue={modality}
                onValueChange={setModality}
                options={[
                  { value: "all", label: t("common.all") },
                  { value: "LLM", label: "LLM" },
                  { value: "Image", label: "Image" },
                  { value: "Video", label: "Video" },
                  { value: "Audio", label: "Audio" },
                ]}
              />
            </Panel>

            <DataTable
              columns={columns}
              rows={filtered}
              rowKey={(r) => r.id}
              selectedKey={activeModel.id}
              onRowSelect={(r) => setSelectedId(r.id)}
              emptyMessage="No models match the active filter."
            />
          </div>

          <Panel id="request-inspector" className="flex min-w-0 flex-col">
            <PanelHeader
              title={
                <div className="flex flex-wrap items-center gap-2">
                  <span>{t("docs.requestInspector")}</span>
                  <Badge tone="accent" className="tabular-mono">
                    {activeModel.id}
                  </Badge>
                </div>
              }
            />

            <div className="space-y-5 p-4">
              <Tabs defaultValue="curl">
                <TabsList>
                  <TabsTrigger value="curl">cURL</TabsTrigger>
                  <TabsTrigger value="python">Python</TabsTrigger>
                  <TabsTrigger value="typescript">TypeScript</TabsTrigger>
                </TabsList>
                <TabsContent value="curl">
                  <CodeBlock
                    code={snippets.curl}
                    copyLabel={t("common.copy")}
                    copiedLabel={t("common.copied")}
                  />
                </TabsContent>
                <TabsContent value="python">
                  <CodeBlock
                    code={snippets.python}
                    copyLabel={t("common.copy")}
                    copiedLabel={t("common.copied")}
                  />
                </TabsContent>
                <TabsContent value="typescript">
                  <CodeBlock
                    code={snippets.typescript}
                    copyLabel={t("common.copy")}
                    copiedLabel={t("common.copied")}
                  />
                </TabsContent>
              </Tabs>

              <div>
                <div className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                  {t("docs.parameterReference")}
                </div>
                <div className="mt-2 divide-y divide-hairline border-t border-b border-hairline">
                  {activeModel.params.map((p) => (
                    <div
                      key={p.name}
                      className="flex flex-wrap items-baseline justify-between gap-2 py-2 text-[12px]"
                    >
                      <div className="flex items-center gap-2 tabular-mono">
                        <span className="font-medium text-primary">{p.name}</span>
                        <span className="text-tertiary">{p.type}</span>
                      </div>
                      <span className="text-secondary">{p.desc}</span>
                    </div>
                  ))}
                </div>
              </div>

              <div id="async-lifecycle">
                <div className="text-[12px] font-medium text-secondary">
                  {t("docs.asyncLifecycle")}
                </div>
                <div className="mt-2 flex flex-wrap items-center gap-2 text-[12px] tabular-mono">
                  <Badge>queued</Badge>
                  <span className="text-tertiary">-&gt;</span>
                  <Badge>in_progress</Badge>
                  <span className="text-tertiary">-&gt;</span>
                  <Badge tone="accent">completed / failed</Badge>
                </div>
              </div>
            </div>
          </Panel>
        </div>
      </main>

      <footer className="mt-8 border-t border-hairline bg-panel">
        <div className="mx-auto flex max-w-[1400px] flex-wrap items-center justify-between gap-3 px-4 py-4 text-[12px] text-tertiary md:px-6">
          <span>
            {brand.brandName} · {brand.subtitle}
          </span>
          <div className="flex items-center gap-4">
            <button
              type="button"
              onClick={() => onNavigate("/portal")}
              className="text-secondary hover:text-primary cursor-pointer"
            >
              {t("common.portal")}
            </button>
            {!brand.hideAttribution ? (
              <span data-testid="agpl-attribution">{t("common.poweredBy")}</span>
            ) : null}
          </div>
        </div>
      </footer>
    </div>
  );
}
