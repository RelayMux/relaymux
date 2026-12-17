import { KeyRound } from "lucide-react";
import { useEffect, useState } from "react";
import {
  Input,
  Panel,
  PanelHeader,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from "@/components/ui";
import { PageHeader } from "@/components/ui/pro-layout";
import { useI18n } from "@/i18n";
import { apiRequest } from "@/lib/api";
import { PortalPlaygroundChat } from "./PortalPlaygroundChat";
import { PortalPlaygroundImage } from "./PortalPlaygroundImage";
import type { PortalPublicModel } from "./types";

function modalityOf(raw: string): string {
  const lower = (raw || "").toLowerCase();
  if (lower === "image" || lower === "video" || lower === "audio" || lower === "embedding") {
    return lower;
  }
  return "llm";
}

export function PortalPlaygroundSection() {
  const { t } = useI18n();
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

  const llmModels = models.filter((model) => modalityOf(model.modality) === "llm");
  const imageModels = models.filter((model) => modalityOf(model.modality) === "image");

  return (
    <div data-testid="portal-playground" className="space-y-4">
      <PageHeader title={t("portal.playground")} />

      <Panel className="min-w-0">
        <PanelHeader
          title={
            <div className="flex items-center gap-2">
              <KeyRound className="h-4 w-4 text-arco-primary-6" />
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
          <p data-testid="playground-memory-note" className="text-[12px] text-arco-text-2">
            {t("portal.playgroundMemoryNote")}
          </p>
        </div>
      </Panel>

      <Panel className="min-w-0" bodyPadding="default">
        <Tabs defaultValue="chat">
          <TabsList>
            <TabsTrigger value="chat">{t("portal.playgroundChatTab")}</TabsTrigger>
            <TabsTrigger value="image">{t("portal.playgroundImageTab")}</TabsTrigger>
          </TabsList>
          <TabsContent value="chat">
            <PortalPlaygroundChat apiKey={apiKey} models={llmModels} />
          </TabsContent>
          <TabsContent value="image">
            <PortalPlaygroundImage apiKey={apiKey} models={imageModels} />
          </TabsContent>
        </Tabs>
      </Panel>
    </div>
  );
}
