import { useI18n } from "@/i18n";
import { useChatText } from "@/i18n/chat";

export interface ChatMessage {
  role: "user" | "assistant";
  content: string;
}

export interface ChatStreamStats {
  ttftMs: number | null;
  tokens: number | null;
  estimated: boolean;
}

export function ChatHistory({
  messages,
  stats,
  streaming,
}: {
  messages: ChatMessage[];
  stats: ChatStreamStats | null;
  streaming: boolean;
}) {
  const { t } = useI18n();
  const tChat = useChatText();

  return (
    <div
      data-testid="playground-chat-output"
      className="min-w-0 space-y-3 rounded-arco-medium bg-arco-fill-1 p-4"
    >
      {stats ? (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[12px] text-arco-text-2">
          <span data-testid="playground-ttft">
            {tChat("portal.playgroundTtft")}:{" "}
            <span className="tabular-mono text-arco-text-1">
              {stats.ttftMs === null ? "—" : `${stats.ttftMs} ms`}
            </span>
          </span>
          <span data-testid="playground-tokens">
            {tChat("portal.playgroundTokens")}:{" "}
            <span className="tabular-mono text-arco-text-1">
              {stats.tokens === null ? "—" : `${stats.estimated ? "~" : ""}${stats.tokens}`}
            </span>
          </span>
          {streaming ? (
            <span className="text-arco-primary-6">{t("portal.playgroundStreaming")}</span>
          ) : null}
        </div>
      ) : null}

      <div
        role="log"
        aria-label={tChat("portal.playgroundHistoryAria")}
        className="space-y-3"
      >
        {messages.map((message, index) => {
          const isLast = index === messages.length - 1;
          return (
            <div
              key={`${message.role}-${index}`}
              className={index > 0 ? "border-t border-arco-border-2 pt-3" : undefined}
            >
              <div className="text-[12px] font-medium text-arco-text-3">
                {message.role === "user"
                  ? tChat("portal.playgroundRoleUser")
                  : tChat("portal.playgroundRoleAssistant")}
              </div>
              <div
                className={
                  message.role === "user"
                    ? "mt-1 whitespace-pre-wrap break-words text-[14px] text-arco-text-2"
                    : "mt-1 whitespace-pre-wrap break-words text-[14px] text-arco-text-1"
                }
              >
                {message.content ||
                  (message.role === "assistant" && streaming && isLast
                    ? t("portal.playgroundStreaming")
                    : "")}
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}
