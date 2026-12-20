import { useState } from "react";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui";
import { DocsCard, DocsCodeBlock, DocsText, DocsTitle } from "@/components/ui/docs-layout";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { useI18n } from "@/i18n";
import { API_EXAMPLES, buildOperationSnippets, type APITrack } from "./api-examples";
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
    <DocsCard id="api-examples" data-testid="docs-api-examples" className="min-w-0">
      <DocsTitle>{t("docs.apiExamples")}</DocsTitle>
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
            <DocsText type="secondary" className="block break-words text-[13px] tabular-mono">
              {selected.method ?? "POST"} /v1{selected.path.replace("VIDEO_ID", "{id}")}
            </DocsText>
            {selected.noteKey ? <DocsText type="secondary" className="block text-[13px]">{t(selected.noteKey)}</DocsText> : null}
            <Tabs defaultValue="curl">
              <TabsList>
                {LANGUAGES.map((language) => <TabsTrigger key={language} value={language}>{LANGUAGE_NAMES[language]}</TabsTrigger>)}
              </TabsList>
              {LANGUAGES.map((language) => (
                <TabsContent key={language} value={language}>
                  <DocsCodeBlock code={snippets[language]} copyLabel={t("common.copy")}
                    copiedLabel={t("common.copied")} copyFailedLabel={t("common.copyFailed")} />
                </TabsContent>
              ))}
            </Tabs>
          </div>
        </TabsContent>
      </Tabs>
    </DocsCard>
  );
}
