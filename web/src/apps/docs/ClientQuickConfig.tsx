import { Tabs, TabsContent, TabsList, TabsTrigger, Panel, CodeBlock } from "@/components/ui";
import { useMemo } from "react";
import { useI18n } from "@/i18n";
import { buildClientTemplates } from "./m6-clients";

export function ClientQuickConfig({
  baseUrl,
  brandName,
  modelId,
}: {
  baseUrl: string;
  brandName: string;
  modelId: string;
}) {
  const { t } = useI18n();
  const templates = useMemo(
    () => buildClientTemplates(baseUrl, brandName, modelId),
    [baseUrl, brandName, modelId],
  );

  return (
    <Panel id="client-config" data-testid="docs-client-quick-config">
      <div className="border-b border-border px-4 py-4 md:px-5">
        <h2 className="text-base font-semibold text-fg">
          {t("docs.clientConfigTitle")}
        </h2>
        <span className="text-fg-2 text-[13px]">
          {t("docs.clientConfigSubtitle")}
        </span>
      </div>
      <div className="space-y-3 p-4 md:p-5">
        <Tabs defaultValue={templates[0]?.id ?? "claude-code"}>
          <TabsList>
            {templates.map((template) => (
              <TabsTrigger key={template.id} value={template.id}>
                {t(template.labelKey)}
              </TabsTrigger>
            ))}
          </TabsList>
          {templates.map((template) => (
            <TabsContent
              key={template.id}
              value={template.id}
              data-testid={`docs-client-template-${template.id}`}
            >
              <CodeBlock
                code={template.code}
                copyLabel={t("common.copy")}
                copiedLabel={t("common.copied")}
                copyFailedLabel={t("common.copyFailed")}
              />
            </TabsContent>
          ))}
        </Tabs>
        <p className="m-0 text-[12px] leading-5 text-fg-3">{t("docs.clientConfigNote")}</p>
      </div>
    </Panel>
  );
}
