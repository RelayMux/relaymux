import type { ChatMessageKey } from "./en-chat";

export const chatZh: Record<ChatMessageKey, string> = {
  "portal.playgroundSystemPrompt": "系统提示词",
  "portal.playgroundSystemPromptPlaceholder": "可选：应用于每次回复的系统指令",
  "portal.playgroundTemperature": "Temperature",
  "portal.playgroundMaxTokens": "最大 Tokens",
  "portal.playgroundMaxTokensPlaceholder": "默认（由模型决定）",
  "portal.playgroundClear": "清空对话",
  "portal.playgroundTtft": "首字延迟",
  "portal.playgroundTokens": "Tokens",
  "portal.playgroundRoleUser": "你",
  "portal.playgroundRoleAssistant": "助手",
  "portal.playgroundHistoryAria": "对话记录",
  "portal.playgroundInvalidTemperature": "Temperature 必须在 0 到 2 之间。",
  "portal.playgroundInvalidMaxTokens": "最大 Tokens 必须为正整数。",
};
