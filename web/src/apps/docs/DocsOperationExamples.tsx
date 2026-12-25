import { useState } from "react";
import { CodeBlock, Panel, Select, SelectGroup, SelectOption, Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui";
import { API_EXAMPLES, buildOperationSnippets, OPERATION_GROUPS } from "@/components/ui/model-request-examples";
import { useI18n } from "@/i18n";
import type { CatalogRow } from "./catalog";

const LANGUAGES = ["curl", "python", "typescript"] as const;
const LANGUAGE_NAMES = { curl: "cURL", python: "Python", typescript: "TypeScript" };

export function DocsOperationExamples({ baseUrl, activeModel, operation }: {
  baseUrl: string;
  activeModel: CatalogRow | null;
  operation: string | null;
}) {
  const { t } = useI18n();
  const [exampleId, setExampleId] = useState(operation);
  const [language, setLanguage] = useState<(typeof LANGUAGES)[number]>("curl");
  const selected = API_EXAMPLES.find((example) => example.id === exampleId) ?? API_EXAMPLES[0];
  const snippets = buildOperationSnippets(selected, baseUrl, activeModel);

  return (
    <Panel bodyPadding="default" id="api-examples" data-testid="docs-api-examples" className="min-w-0">
      <div className="space-y-3">
        <h2 className="text-base font-semibold text-fg">{t("docs.apiExamples")}</h2>
        <Select id="docs-api-operation" label={t("docs.apiWhatToDo")} value={selected.id}
          onChange={setExampleId} className="w-full max-w-lg" data-testid="docs-api-operation">
          {OPERATION_GROUPS.map(({ id, labelKey }) => (
            <SelectGroup key={id} label={t(labelKey)}>
              {API_EXAMPLES.filter((example) => example.group === id).map((example) => (
                <SelectOption key={example.id} value={example.id}>{t(example.labelKey)}</SelectOption>
              ))}
            </SelectGroup>
          ))}
        </Select>
        <div aria-live="polite" className="space-y-1 text-[13px] text-fg-2">
          <p className="break-words tabular-mono">{selected.method ?? "POST"} /v1{selected.path.replace("VIDEO_ID", "{id}")}</p>
          {selected.noteKey ? <p>{t(selected.noteKey)}</p> : null}
        </div>
        <Tabs value={language} onValueChange={(value) => setLanguage(value as typeof language)}>
          <TabsList>
            {LANGUAGES.map((lang) => <TabsTrigger key={lang} value={lang}>{LANGUAGE_NAMES[lang]}</TabsTrigger>)}
          </TabsList>
          {LANGUAGES.map((lang) => (
            <TabsContent key={lang} value={lang}>
              <CodeBlock key={selected.id} code={snippets[lang]} />
            </TabsContent>
          ))}
        </Tabs>
      </div>
    </Panel>
  );
}
