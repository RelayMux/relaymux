import { KeyRound } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import {
  Button,
  Input,
  ModelVendorIcon,
  Panel,
  PanelHeader,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from "@/components/ui";
import { Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { PageHeader } from "@/components/ui/pro-layout";
import { useI18n } from "@/i18n";
import { usePlaygroundText } from "@/i18n/playground";
import type { MessageKey } from "@/i18n/en";
import { apiRequest } from "@/lib/api";
import { modalityKey } from "./PortalMarketUtils";
import { PortalPlaygroundAudio } from "./PortalPlaygroundAudio";
import { PortalPlaygroundChat } from "./PortalPlaygroundChat";
import { PortalPlaygroundImage } from "./PortalPlaygroundImage";
import { PortalPlaygroundVideo } from "./PortalPlaygroundVideo";
import type { PortalPublicModel } from "./types";

export function PortalPlaygroundSection() {
  const { t } = useI18n();
  const tx = usePlaygroundText();
  // The virtual API key is intentionally held only in React state memory.
  const [apiKey, setApiKey] = useState("");
  const [models, setModels] = useState<PortalPublicModel[]>([]);

  useEffect(() => {
    let active = true;
    apiRequest<{ data?: PortalPublicModel[] }>("/api/v1/public/models")
      .then((res) => {
        if (active) setModels(res.data ?? []);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, []);

  const llmModels = models.filter((model) => modalityKey(model.modality) === "llm");
  const imageModels = models.filter((model) => modalityKey(model.modality) === "image");
  const audioModels = models.filter((model) => modalityKey(model.modality) === "audio");
  const videoModels = models.filter((model) => modalityKey(model.modality) === "video");
  const rerankModels = models.filter((model) => modalityKey(model.modality) === "rerank");
  const embeddingModels = models.filter((model) => modalityKey(model.modality) === "embedding");

  return (
    <div data-testid="portal-playground" className="space-y-4">
      <PageHeader title={t("portal.playground")} />

      <Panel className="min-w-0">
        <PanelHeader
          title={
            <div className="flex items-center gap-2">
              <KeyRound className="h-4 w-4 text-primary" />
              <span>{t("portal.playgroundKey")}</span>
            </div>
          }
        />
        <div className="max-w-2xl space-y-2 p-4">
          <Input
            id="portal-playground-key"
            type="password"
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
            placeholder={t("portal.playgroundKeyPlaceholder")}
            aria-label={t("portal.playgroundKey")}
            autoComplete="off"
            spellCheck={false}
            leadingIcon={<KeyRound className="h-3.5 w-3.5" />}
            className="tabular-mono"
            data-testid="playground-api-key"
          />
          <p data-testid="playground-memory-note" className="text-[12px] text-fg-2">
            {t("portal.playgroundMemoryNote")}
          </p>
        </div>
      </Panel>

      <Panel className="min-w-0" bodyPadding="default">
        <Tabs defaultValue="chat">
          <TabsList>
            <TabsTrigger value="chat">{t("portal.playgroundChatTab")}</TabsTrigger>
            <TabsTrigger value="image">{t("portal.playgroundImageTab")}</TabsTrigger>
            <TabsTrigger value="audio" data-testid="playground-tab-audio">{tx("playground.tabAudio")}</TabsTrigger>
            <TabsTrigger value="video" data-testid="playground-tab-video">{tx("playground.tabVideo")}</TabsTrigger>
            <TabsTrigger value="retrieval">{t("portal.retrievalTab")}</TabsTrigger>
            <TabsTrigger value="examples">{t("docs.apiExamples")}</TabsTrigger>
          </TabsList>
          <TabsContent value="chat">
            <PortalPlaygroundChat apiKey={apiKey} models={llmModels} />
          </TabsContent>
          <TabsContent value="image">
            <PortalPlaygroundImage apiKey={apiKey} models={imageModels} />
          </TabsContent>
          <TabsContent value="audio">
            <PortalPlaygroundAudio apiKey={apiKey} models={audioModels} />
          </TabsContent>
          <TabsContent value="video">
            <PortalPlaygroundVideo apiKey={apiKey} models={videoModels} />
          </TabsContent>
          <TabsContent value="retrieval">
            <PortalRetrievalPlayground apiKey={apiKey} rerankModels={rerankModels} embeddingModels={embeddingModels} />
          </TabsContent>
          <TabsContent value="examples">
            <PortalExampleLinks />
          </TabsContent>
        </Tabs>
      </Panel>
    </div>
  );
}

function PortalRetrievalPlayground({ apiKey, rerankModels, embeddingModels }: {
  apiKey: string;
  rerankModels: PortalPublicModel[];
  embeddingModels: PortalPublicModel[];
}) {
  const { t } = useI18n();
  const [mode, setMode] = useState("rerank");
  const [model, setModel] = useState("");
  const [query, setQuery] = useState("");
  const [documents, setDocuments] = useState("");
  const [result, setResult] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const source = useRef<AbortController | null>(null);
  const rerank = mode === "rerank";
  const models = rerank ? rerankModels : embeddingModels;
  const selected = models.some((item) => item.id === model) ? model : models[0]?.id ?? "";

  useEffect(() => () => source.current?.abort(), []);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (source.current) return;
    setError("");
    setResult("");
    if (!apiKey.trim()) {
      setError(t("portal.playgroundNeedKey"));
      return;
    }
    if (!selected) {
      setError(t("portal.playgroundNoModels"));
      return;
    }
    const input = documents.split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
    if (!input.length || (rerank && !query.trim())) {
      setError(t("portal.retrievalMissingInput"));
      return;
    }
    const controller = new AbortController();
    source.current = controller;
    setBusy(true);
    try {
      const res = await fetch(rerank ? "/v1/rerank" : "/v1/embeddings", {
        method: "POST",
        credentials: "omit",
        signal: controller.signal,
        headers: { "Content-Type": "application/json", Authorization: `Bearer ${apiKey.trim()}` },
        body: JSON.stringify(rerank
          ? { model: selected, query: query.trim(), documents: input, top_n: Math.min(input.length, 5), return_documents: true }
          : { model: selected, input }),
      });
      if (!res.ok) {
        setError(`${t("portal.playgroundError")} (HTTP ${res.status})`);
        return;
      }
      setResult(JSON.stringify(await res.json(), null, 2));
    } catch {
      if (!controller.signal.aborted) setError(t("portal.playgroundError"));
    } finally {
      if (source.current === controller) {
        source.current = null;
        setBusy(false);
      }
    }
  }

  return (
    <form onSubmit={(event) => void submit(event)} className="min-w-0 space-y-3">
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Select label={t("docs.apiOperation")} value={mode} onChange={(value) => {
          setMode(value);
          setModel("");
          setResult("");
          setError("");
        }} disabled={busy}>
          <SelectOption value="rerank">{t("docs.apiRerank")}</SelectOption>
          <SelectOption value="embeddings">{t("docs.apiEmbeddings")}</SelectOption>
        </Select>
        <Select id="playground-retrieval-model" label={t("portal.playgroundModel")} value={selected}
          onChange={setModel} disabled={busy || !models.length} placeholder={t("portal.playgroundNoModels")}>
          {models.map((item) => (
            <SelectOption key={item.id} value={item.id}>
              <span className="inline-flex min-w-0 items-center gap-2">
                <ModelVendorIcon modelId={item.id} displayName={item.display_name} size="sm" />
                <span className="truncate">{item.id}</span>
              </span>
            </SelectOption>
          ))}
        </Select>
      </div>
      {rerank ? (
        <Input id="playground-retrieval-query" label={t("portal.retrievalQuery")} value={query}
          onChange={(e) => setQuery(e.target.value)} disabled={busy} />
      ) : null}
      <TextArea id="playground-retrieval-input" label={t(rerank ? "portal.retrievalDocuments" : "portal.retrievalTexts")}
        value={documents} onChange={(e) => setDocuments(e.target.value)} rows={4} disabled={busy} />
      <Button type="submit" variant="primary" loading={busy} disabled={busy || !models.length}>
        {t("portal.playgroundSend")}
      </Button>
      {error ? <p role="alert" className="m-0 text-[13px] text-negative-fg">{error}</p> : null}
      {result ? (
        <pre aria-label={t("portal.playgroundResult")} className="m-0 max-h-96 max-w-full overflow-auto rounded-md bg-surface p-3 text-[12px] tabular-mono">
          {result}
        </pre>
      ) : null}
    </form>
  );
}

const REFERENCE_GROUPS: Array<{ title: MessageKey; entries: Array<[string, MessageKey, string]> }> = [
  { title: "docs.apiTrackStandard", entries: [
    ["embeddings", "docs.apiEmbeddings", "POST /v1/embeddings"],
    ["rerank", "docs.apiRerank", "POST /v1/rerank"],
    ["image-edits", "docs.apiImageEdits", "POST /v1/images/edits"],
    ["speech", "docs.apiSpeech", "POST /v1/audio/speech"],
    ["transcriptions", "docs.apiTranscriptions", "POST /v1/audio/transcriptions"],
    ["translations", "docs.apiTranslations", "POST /v1/audio/translations"],
    ["video-status", "docs.apiVideoStatus", "GET /v1/videos/{id}"],
    ["video-content", "docs.apiVideoContent", "GET /v1/videos/{id}/content"],
  ] },
  { title: "docs.apiTrackNative", entries: [
    ["audio-generations", "docs.apiAudioGenerations", "POST /v1/audio/generations"],
    ["music", "docs.apiMusic", "POST /v1/audio/music"],
  ] },
];

function PortalExampleLinks() {
  const { t } = useI18n();
  return (
    <div className="grid min-w-0 gap-4 lg:grid-cols-2">
      {REFERENCE_GROUPS.map(({ title, entries }) => (
        <section key={title} className="min-w-0">
          <h3 className="m-0 mb-2 text-[14px] font-medium text-fg">{t(title)}</h3>
          <ul className="m-0 space-y-2 p-0">
            {entries.map(([id, label, path]) => (
              <li key={id} className="list-none">
                <a className="block rounded-md border border-border p-2 text-[14px] text-primary"
                  href={`/docs/quickstart?example=${id}#api-examples`}>
                  {t(label)}
                  <code className="block break-all text-[12px] text-fg-2 tabular-mono">{path}</code>
                </a>
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}
