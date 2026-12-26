/**
 * Model vendor icon registry and resolver (separated from client product icons).
 * Brand SVG assets come from @lobehub/icons-static-svg (MIT License).
 * Copyright (c) 2023 LobeHub — https://github.com/lobehub/lobe-icons
 * See web/THIRD_PARTY_NOTICES.md for the full MIT license text.
 */

import {
  CLIENT_PRODUCT_ASSETS,
  MODEL_VENDOR_ASSETS,
  REGISTERED_BRAND_SVG_COUNT,
  type BrandSvgAsset,
  type ClientProductAssetId,
  type ModelVendorIconId,
} from "./brand-icon-assets";
import { resolveClientProductIcon, type ClientProductIconId } from "./brand-icon-clients";

export {
  CLIENT_PRODUCT_ASSETS,
  MODEL_VENDOR_ASSETS,
  REGISTERED_BRAND_SVG_COUNT,
  resolveClientProductIcon,
  type BrandSvgAsset,
  type ClientProductAssetId,
  type ClientProductIconId,
  type ModelVendorIconId,
};

export interface ModelVendorIconHints {
  series?: string | null;
  displayName?: string | null;
}

interface VendorRule {
  readonly id: ModelVendorIconId;
  readonly pattern: RegExp;
}

// Separator-aware patterns avoid matching short tokens inside unrelated names
// (e.g., "o1"/"o3"/"o4", "yi", "wan", "veo", "glm", "tts").
const B = "(?:^|[\\s/_.:-])";
const E = "(?:$|[\\s/_.:-])";

function token(expr: string): RegExp {
  return new RegExp(`${B}(?:${expr})${E}`, "i");
}

// Ordered from specific model families to broader vendor prefixes.
const VENDOR_RULES: readonly VendorRule[] = [
  { id: "claude", pattern: token("claude(?:-[a-z0-9.]+)?") },
  { id: "anthropic", pattern: token("anthropic") },
  { id: "gemini", pattern: token("gemini(?:-[a-z0-9.]+)?") },
  { id: "google", pattern: token("google|imagen|veo|gemma|palm|learnlm") },
  { id: "deepseek", pattern: token("deepseek|deep-seek") },
  { id: "qwen", pattern: token("qwen(?:\\d*(?:\\.\\d+)?)?|qwq|qvq|wan(?:\\d*(?:\\.\\d+)?)?|wanx|tongyi|dashscope|alibaba|cosyvoice") },
  { id: "doubao", pattern: token("doubao|seed(?:ance|ream|edit|tts)?|seed") },
  { id: "volcengine", pattern: token("volcengine|volc|bytedance|ark") },
  { id: "hailuo", pattern: token("hailuo") },
  { id: "minimax", pattern: token("minimax|abab") },
  { id: "kling", pattern: token("kling|kwai|kuaishou|kolors") },
  { id: "zhipu", pattern: token("zhipu|chatglm|glm|cogvideo|cogview|bigmodel|codegeex") },
  { id: "meta", pattern: token("meta|meta-llama|llama|codellama") },
  { id: "mistral", pattern: token("mistral|codestral|pixtral|ministral|mixtral|devstral") },
  { id: "grok", pattern: token("grok") },
  { id: "xai", pattern: token("xai|x-ai") },
  { id: "flux", pattern: token("flux(?:\\d*(?:\\.\\d+)?)?") },
  { id: "bfl", pattern: token("bfl|black-forest-labs|blackforest") },
  { id: "kimi", pattern: token("kimi") },
  { id: "moonshot", pattern: token("moonshot|moonshotai") },
  { id: "stepfun", pattern: token("stepfun|step(?:\\d+)?") },
  { id: "hunyuan", pattern: token("hunyuan|tencent") },
  { id: "baidu", pattern: token("baidu|ernie|wenxin|qianfan") },
  { id: "vidu", pattern: token("vidu|shengshu") },
  { id: "elevenlabs", pattern: token("elevenlabs|eleven") },
  { id: "cohere", pattern: token("cohere|command-r(?:\\+)?|command-a|rerank-(?:english|multilingual)") },
  { id: "perplexity", pattern: token("perplexity|sonar") },
  { id: "openai", pattern: token("openai|gpt(?:[-]?\\d[a-z0-9.]*)?|chatgpt|o1|o3|o4|whisper|tts|dall-?e|sora|text-embedding-(?:3|ada)") },
];

function matchText(value: string | null | undefined): ModelVendorIconId | null {
  if (!value) return null;
  const normalized = value.trim();
  if (!normalized) return null;
  for (const rule of VENDOR_RULES) {
    if (rule.pattern.test(normalized)) {
      return rule.id;
    }
  }
  return null;
}

export function resolveModelVendorIcon(
  modelId: string | null | undefined,
  hints?: ModelVendorIconHints,
): ModelVendorIconId | null {
  return (
    matchText(modelId) ??
    matchText(hints?.series) ??
    matchText(hints?.displayName) ??
    null
  );
}
