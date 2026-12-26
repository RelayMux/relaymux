import { ClientProductIcon, Tabs, TabsContent, TabsList, TabsTrigger, Panel, CodeBlock } from "@/components/ui";
import { useEffect, useMemo, useRef } from "react";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import { buildClientTemplates, clientTemplateLabel, type ClientTemplateId } from "./m6-clients";

export function ClientQuickConfig({
  baseUrl,
  brandName,
  modelId,
  client,
  onClientChange,
}: {
  baseUrl: string;
  brandName: string;
  modelId: string;
  client: string | null;
  onClientChange: (client: ClientTemplateId) => void;
}) {
  const { t } = useI18n();
  const ts = useStorefrontText();
  const templates = useMemo(
    () => buildClientTemplates(baseUrl, brandName, modelId, window.location.origin),
    [baseUrl, brandName, modelId],
  );
  const current = templates.find((template) => template.id === client)?.id ?? "claude-code";
  const tabsRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const list = tabsRef.current;
    const active = list?.querySelector("[data-state='active']");
    if (!list || !active) return;
    const tab = active.getBoundingClientRect();
    const viewport = list.getBoundingClientRect();
    if (tab.left < viewport.left || tab.right > viewport.right) {
      list.scrollLeft += tab.left - viewport.left;
    }
  }, [current]);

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
        <Tabs value={current} onValueChange={(id) => {
          const template = templates.find((item) => item.id === id);
          if (template) onClientChange(template.id);
        }}>
          <TabsList ref={tabsRef} aria-label={t("docs.clientConfigTitle")}>
            {templates.map((template) => (
              <TabsTrigger key={template.id} value={template.id}>
                <ClientProductIcon clientId={template.id} size="sm" />
                <span>{clientTemplateLabel(template.labelKey, t, ts)}</span>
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
