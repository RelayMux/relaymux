/**
 * Client product icon resolution — strictly separated from model vendor mapping.
 * Brand SVG assets come from @lobehub/icons-static-svg (MIT License).
 * Copyright (c) 2023 LobeHub — https://github.com/lobehub/lobe-icons
 */

import type { ClientProductAssetId } from "./brand-icon-assets";

export type ClientProductIconId = ClientProductAssetId | "curl";

const CLIENT_ALIASES: Readonly<Record<string, ClientProductIconId>> = {
  "claude-code": "claude-code",
  claudecode: "claude-code",
  "claude_code": "claude-code",
  "codex-cli": "codex-cli",
  codex: "codex-cli",
  "codex_cli": "codex-cli",
  cursor: "cursor",
  "cherry-studio": "cherry-studio",
  cherrystudio: "cherry-studio",
  "cherry_studio": "cherry-studio",
  "openai-sdk": "openai-sdk",
  openai: "openai-sdk",
  "openai_sdk": "openai-sdk",
  "anthropic-sdk": "anthropic-sdk",
  anthropic: "anthropic-sdk",
  "anthropic_sdk": "anthropic-sdk",
  "gemini-sdk": "gemini-sdk",
  "google-genai": "gemini-sdk",
  "gemini_sdk": "gemini-sdk",
  gemini: "gemini-sdk",
  cline: "cline",
  opencode: "opencode",
  "open-code": "opencode",
  "open_code": "opencode",
  mcp: "mcp",
  "model-context-protocol": "mcp",
  curl: "curl",
};

export function resolveClientProductIcon(clientId: string | null | undefined): ClientProductIconId | null {
  if (!clientId) return null;
  const normalized = clientId.trim().toLowerCase();
  if (!normalized) return null;
  if (Object.hasOwn(CLIENT_ALIASES, normalized)) {
    return CLIENT_ALIASES[normalized];
  }
  return null;
}
