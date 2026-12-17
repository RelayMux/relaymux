import { useMemo } from "react";
import {
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from "@/components/ui";
import { DocsCard, DocsCodeBlock, DocsText, DocsTitle } from "@/components/ui/docs-layout";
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
    <DocsCard id="client-config" data-testid="docs-client-quick-config" bodyStyle={{ padding: 0 }}>
      <div className="border-b border-arco-border-2 px-4 py-4 md:px-5">
        <DocsTitle>
          {t("docs.clientConfigTitle")}
        </DocsTitle>
        <DocsText type="secondary" className="text-[13px]">
          {t("docs.clientConfigSubtitle")}
        </DocsText>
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
              <DocsCodeBlock
                code={template.code}
                copyLabel={t("common.copy")}
                copiedLabel={t("common.copied")}
                copyFailedLabel={t("common.copyFailed")}
              />
            </TabsContent>
          ))}
        </Tabs>
        <p className="m-0 text-[12px] leading-5 text-arco-text-3">{t("docs.clientConfigNote")}</p>
      </div>
    </DocsCard>
  );
}
