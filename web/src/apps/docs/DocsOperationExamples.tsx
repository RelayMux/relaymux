import { Tabs, TabsContent, TabsList, TabsTrigger, Panel, CodeBlock } from "@/components/ui";
import { useState } from "react";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { useI18n } from "@/i18n";
import { API_EXAMPLES, buildOperationSnippets, type APITrack } from "@/components/ui/model-request-examples";
import type { CatalogRow } from "./catalog";

const LANGUAGES = ["curl", "python", "typescript"] as const;
const LANGUAGE_NAMES = { curl: "cURL", python: "Python", typescript: "TypeScript" };

export function DocsOperationExamples({ baseUrl, activeModel }: { baseUrl: string; activeModel: CatalogRow | null }) {
  const { t } = useI18n();
  const [initial] = useState(() => {
    const id = new URLSearchParams(window.location.search).get("example");
    return API_EXAMPLES.find((example) => example.id === id);
  });
  const [track, setTrack] = useState<APITrack>(initial?.track ?? "standard");
  const [exampleId, setExampleId] = useState(initial?.id ?? "embeddings");
  const examples = API_EXAMPLES.filter((example) => example.track === track);
  const selected = examples.find((example) => example.id === exampleId) ?? examples[0];
  const snippets = buildOperationSnippets(selected, baseUrl, activeModel);

  function changeTrack(value: string) {
    if (value === "standard" || value === "native") {
      setTrack(value);
      setExampleId("");
    }
  }

  return (
    <Panel bodyPadding="default" id="api-examples" data-testid="docs-api-examples" className="min-w-0">
      <h2 className="text-base font-semibold text-fg">{t("docs.apiExamples")}</h2>
      <Tabs value={track} onValueChange={changeTrack}>
        <TabsList>
          <TabsTrigger value="standard">{t("docs.apiTrackStandard")}</TabsTrigger>
          <TabsTrigger value="native">{t("docs.apiTrackNative")}</TabsTrigger>
        </TabsList>
        <TabsContent key={track} value={track}>
          <div className="space-y-3">
            <Select id="docs-api-operation" label={t("docs.apiOperation")} value={selected.id}
              onChange={setExampleId} className="w-full max-w-lg" data-testid="docs-api-operation">
              {examples.map((example) => (
                <SelectOption key={example.id} value={example.id}>{t(example.labelKey)}</SelectOption>
              ))}
            </Select>
            <span className="text-fg-2 block break-words text-[13px] tabular-mono">
              {selected.method ?? "POST"} /v1{selected.path.replace("VIDEO_ID", "{id}")}
            </span>
            {selected.noteKey ? <span className="text-fg-2 block text-[13px]">{t(selected.noteKey)}</span> : null}
            <Tabs defaultValue="curl">
              <TabsList>
                {LANGUAGES.map((language) => <TabsTrigger key={language} value={language}>{LANGUAGE_NAMES[language]}</TabsTrigger>)}
              </TabsList>
              {LANGUAGES.map((language) => (
                <TabsContent key={language} value={language}>
                  <CodeBlock code={snippets[language]} copyLabel={t("common.copy")}
                    copiedLabel={t("common.copied")} copyFailedLabel={t("common.copyFailed")} />
                </TabsContent>
              ))}
            </Tabs>
          </div>
        </TabsContent>
      </Tabs>
    </Panel>
  );
}
