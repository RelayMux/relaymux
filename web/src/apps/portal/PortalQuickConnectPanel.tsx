import { Check, Copy } from "lucide-react";
import { useState } from "react";
import { Button, ClientProductIcon, CodeBlock, Panel, Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";

export function PortalQuickConnectPanel({
  brand,
  sampleModel,
}: {
  brand: BrandConfig;
  sampleModel: string;
}) {
  const { t } = useI18n();
  const [copiedBase, setCopiedBase] = useState(false);

  const openAiSnippet = `import OpenAI from "openai";\n\nconst client = new OpenAI({\n  baseURL: "${brand.apiBaseUrl}",\n  apiKey: process.env.GATEWAY_API_KEY,\n});\n\nconst res = await client.chat.completions.create({\n  model: "${sampleModel}",\n  messages: [{ role: "user", content: "Ping" }],\n});`;
  const claudeCodeSnippet = `export ANTHROPIC_BASE_URL="${brand.apiBaseUrl.replace(/\/v1$/, "")}"\nexport ANTHROPIC_AUTH_TOKEN="$GATEWAY_API_KEY"\nclaude --model ${sampleModel}`;
  const curlSnippet = `curl ${brand.apiBaseUrl}/chat/completions \\\n  -H "Authorization: Bearer $GATEWAY_API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model":"${sampleModel}","messages":[{"role":"user","content":"Ping"}]}'`;

  async function copyBaseUrl() {
    try {
      await navigator.clipboard.writeText(brand.apiBaseUrl);
    } catch {
      // Ignore clipboard failures in restricted environments.
    }
    setCopiedBase(true);
    window.setTimeout(() => setCopiedBase(false), 1500);
  }

  return (
    <Panel className="min-w-0" bodyPadding="default">
      <div className="flex min-w-0 flex-col gap-3">
        <h2 className="m-0 text-[16px] font-medium leading-6 text-fg">
          {t("portal.quickConnect")}
        </h2>
        <div className="flex items-center justify-between gap-2 rounded-md bg-hover py-1 pl-3 pr-1 text-[14px]">
          <div className="min-w-0 truncate">
            <span className="mr-2 text-[12px] uppercase tracking-[0.06em] text-fg-3">
              {t("docs.baseUrl")}
            </span>
            <span className="tabular-mono text-primary">{brand.apiBaseUrl}</span>
          </div>
          <Button
            size="icon"
            variant="ghost"
            onClick={() => void copyBaseUrl()}
            aria-label={t("docs.copyBaseUrl")}
            className="shrink-0"
          >
            {copiedBase ? <Check className="h-3.5 w-3.5 text-positive-fg" /> : <Copy className="h-3.5 w-3.5" />}
          </Button>
        </div>
        <Tabs defaultValue="openai">
          <TabsList>
            <TabsTrigger value="openai">
              <ClientProductIcon clientId="openai-sdk" size="sm" />
              <span>OpenAI SDK</span>
            </TabsTrigger>
            <TabsTrigger value="claude">
              <ClientProductIcon clientId="claude-code" size="sm" />
              <span>Claude Code</span>
            </TabsTrigger>
            <TabsTrigger value="curl">
              <ClientProductIcon clientId="curl" size="sm" />
              <span>cURL</span>
            </TabsTrigger>
          </TabsList>
          <TabsContent value="openai">
            <CodeBlock code={openAiSnippet} copyLabel={t("common.copy")} copiedLabel={t("common.copied")} />
          </TabsContent>
          <TabsContent value="claude">
            <CodeBlock code={claudeCodeSnippet} copyLabel={t("common.copy")} copiedLabel={t("common.copied")} />
          </TabsContent>
          <TabsContent value="curl">
            <CodeBlock code={curlSnippet} copyLabel={t("common.copy")} copiedLabel={t("common.copied")} />
          </TabsContent>
        </Tabs>
      </div>
    </Panel>
  );
}
