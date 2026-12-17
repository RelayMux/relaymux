export const chatEn = {
  "portal.playgroundSystemPrompt": "System Prompt",
  "portal.playgroundSystemPromptPlaceholder": "Optional instructions applied to every reply",
  "portal.playgroundTemperature": "Temperature",
  "portal.playgroundMaxTokens": "Max Tokens",
  "portal.playgroundMaxTokensPlaceholder": "Provider default",
  "portal.playgroundClear": "Clear Conversation",
  "portal.playgroundTtft": "TTFT",
  "portal.playgroundTokens": "Tokens",
  "portal.playgroundRoleUser": "You",
  "portal.playgroundRoleAssistant": "Assistant",
  "portal.playgroundHistoryAria": "Conversation",
  "portal.playgroundInvalidTemperature": "Temperature must be between 0 and 2.",
  "portal.playgroundInvalidMaxTokens": "Max tokens must be a positive integer.",
} as const;

export type ChatMessageKey = keyof typeof chatEn;
