import { useMemo } from "react";
import {
  CodeBlock,
  Panel,
  PanelHeader,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from "@/components/ui";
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
    <Panel id="client-config" data-testid="docs-client-quick-config" className="min-w-0">
      <PanelHeader
        title={<h2 className="text-[16px] font-semibold text-primary">{t("docs.clientConfigTitle")}</h2>}
        subtitle={t("docs.clientConfigSubtitle")}
      />
      <div className="space-y-3 p-5">
        <Tabs defaultValue={templates[0]?.id ?? "claude-code"}>
          <TabsList className="flex h-auto flex-wrap justify-start gap-1">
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
        <p className="text-[12px] text-tertiary">{t("docs.clientConfigNote")}</p>
      </div>
    </Panel>
  );
}
