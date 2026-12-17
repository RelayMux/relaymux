import { KeyRound } from "lucide-react";
import { useEffect, useState } from "react";
import {
  Input,
  Panel,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from "@/components/ui";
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
    <div data-testid="portal-playground" className="space-y-6">
      <header className="min-w-0">
        <h1 className="text-[24px] font-semibold tracking-[-0.02em] text-primary">{t("portal.playground")}</h1>
      </header>

      <Panel className="p-5">
        <div className="flex max-w-2xl flex-col gap-3">
          <Input
            id="portal-playground-key"
            label={t("portal.playgroundKey")}
            type="password"
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
            placeholder={t("portal.playgroundKeyPlaceholder")}
            autoComplete="off"
            spellCheck={false}
            leadingIcon={<KeyRound className="h-3.5 w-3.5" />}
            className="tabular-mono"
            data-testid="playground-api-key"
          />
          <div
            data-testid="playground-memory-note"
            className="text-[14px] text-secondary"
          >
            {t("portal.playgroundMemoryNote")}
          </div>
        </div>
      </Panel>

      <Panel>
        <Tabs defaultValue="chat" className="p-5">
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
