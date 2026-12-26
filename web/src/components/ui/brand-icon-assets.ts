/**
 * Static, on-demand SVG asset imports from @lobehub/icons-static-svg (MIT License).
 * Copyright (c) 2023 LobeHub — https://github.com/lobehub/lobe-icons
 * See web/THIRD_PARTY_NOTICES.md for the full MIT license text.
 *
 * Only individually imported icons below are bundled by Vite; never use glob
 * imports or external CDN URLs here.
 */

import anthropicSvg from "@lobehub/icons-static-svg/icons/anthropic.svg";
import baiduColorSvg from "@lobehub/icons-static-svg/icons/baidu-color.svg";
import bflSvg from "@lobehub/icons-static-svg/icons/bfl.svg";
import cherryStudioColorSvg from "@lobehub/icons-static-svg/icons/cherrystudio-color.svg";
import claudeCodeColorSvg from "@lobehub/icons-static-svg/icons/claudecode-color.svg";
import claudeColorSvg from "@lobehub/icons-static-svg/icons/claude-color.svg";
import clineSvg from "@lobehub/icons-static-svg/icons/cline.svg";
import codexColorSvg from "@lobehub/icons-static-svg/icons/codex-color.svg";
import cohereColorSvg from "@lobehub/icons-static-svg/icons/cohere-color.svg";
import cursorSvg from "@lobehub/icons-static-svg/icons/cursor.svg";
import deepseekColorSvg from "@lobehub/icons-static-svg/icons/deepseek-color.svg";
import doubaoColorSvg from "@lobehub/icons-static-svg/icons/doubao-color.svg";
import elevenlabsSvg from "@lobehub/icons-static-svg/icons/elevenlabs.svg";
import fluxSvg from "@lobehub/icons-static-svg/icons/flux.svg";
import geminiColorSvg from "@lobehub/icons-static-svg/icons/gemini-color.svg";
import googleColorSvg from "@lobehub/icons-static-svg/icons/google-color.svg";
import grokSvg from "@lobehub/icons-static-svg/icons/grok.svg";
import hailuoColorSvg from "@lobehub/icons-static-svg/icons/hailuo-color.svg";
import hunyuanColorSvg from "@lobehub/icons-static-svg/icons/hunyuan-color.svg";
import kimiSvg from "@lobehub/icons-static-svg/icons/kimi.svg";
import klingColorSvg from "@lobehub/icons-static-svg/icons/kling-color.svg";
import mcpSvg from "@lobehub/icons-static-svg/icons/mcp.svg";
import metaColorSvg from "@lobehub/icons-static-svg/icons/meta-color.svg";
import minimaxColorSvg from "@lobehub/icons-static-svg/icons/minimax-color.svg";
import mistralColorSvg from "@lobehub/icons-static-svg/icons/mistral-color.svg";
import moonshotSvg from "@lobehub/icons-static-svg/icons/moonshot.svg";
import openaiSvg from "@lobehub/icons-static-svg/icons/openai.svg";
import opencodeSvg from "@lobehub/icons-static-svg/icons/opencode.svg";
import perplexityColorSvg from "@lobehub/icons-static-svg/icons/perplexity-color.svg";
import qwenColorSvg from "@lobehub/icons-static-svg/icons/qwen-color.svg";
import stepfunColorSvg from "@lobehub/icons-static-svg/icons/stepfun-color.svg";
import viduColorSvg from "@lobehub/icons-static-svg/icons/vidu-color.svg";
import volcengineColorSvg from "@lobehub/icons-static-svg/icons/volcengine-color.svg";
import xaiSvg from "@lobehub/icons-static-svg/icons/xai.svg";
import zhipuColorSvg from "@lobehub/icons-static-svg/icons/zhipu-color.svg";

export type BrandIconRenderMode = "color" | "mask";

export interface BrandSvgAsset {
  readonly src: string;
  readonly mode: BrandIconRenderMode;
}

export const MODEL_VENDOR_ASSETS = {
  openai: { src: openaiSvg, mode: "mask" },
  anthropic: { src: anthropicSvg, mode: "mask" },
  claude: { src: claudeColorSvg, mode: "color" },
  google: { src: googleColorSvg, mode: "color" },
  gemini: { src: geminiColorSvg, mode: "color" },
  deepseek: { src: deepseekColorSvg, mode: "color" },
  qwen: { src: qwenColorSvg, mode: "color" },
  doubao: { src: doubaoColorSvg, mode: "color" },
  volcengine: { src: volcengineColorSvg, mode: "color" },
  minimax: { src: minimaxColorSvg, mode: "color" },
  hailuo: { src: hailuoColorSvg, mode: "color" },
  kling: { src: klingColorSvg, mode: "color" },
  zhipu: { src: zhipuColorSvg, mode: "color" },
  meta: { src: metaColorSvg, mode: "color" },
  mistral: { src: mistralColorSvg, mode: "color" },
  xai: { src: xaiSvg, mode: "mask" },
  grok: { src: grokSvg, mode: "mask" },
  bfl: { src: bflSvg, mode: "mask" },
  flux: { src: fluxSvg, mode: "mask" },
  moonshot: { src: moonshotSvg, mode: "mask" },
  kimi: { src: kimiSvg, mode: "mask" },
  stepfun: { src: stepfunColorSvg, mode: "color" },
  hunyuan: { src: hunyuanColorSvg, mode: "color" },
  baidu: { src: baiduColorSvg, mode: "color" },
  vidu: { src: viduColorSvg, mode: "color" },
  elevenlabs: { src: elevenlabsSvg, mode: "mask" },
  cohere: { src: cohereColorSvg, mode: "color" },
  perplexity: { src: perplexityColorSvg, mode: "color" },
} as const satisfies Record<string, BrandSvgAsset>;

export const CLIENT_PRODUCT_ASSETS = {
  "claude-code": { src: claudeCodeColorSvg, mode: "color" },
  "codex-cli": { src: codexColorSvg, mode: "color" },
  cursor: { src: cursorSvg, mode: "mask" },
  "cherry-studio": { src: cherryStudioColorSvg, mode: "color" },
  "openai-sdk": { src: openaiSvg, mode: "mask" },
  "anthropic-sdk": { src: anthropicSvg, mode: "mask" },
  "gemini-sdk": { src: geminiColorSvg, mode: "color" },
  cline: { src: clineSvg, mode: "mask" },
  opencode: { src: opencodeSvg, mode: "mask" },
  mcp: { src: mcpSvg, mode: "mask" },
} as const satisfies Record<string, BrandSvgAsset>;

export type ModelVendorIconId = keyof typeof MODEL_VENDOR_ASSETS;
export type ClientProductAssetId = keyof typeof CLIENT_PRODUCT_ASSETS;

export const REGISTERED_BRAND_SVG_COUNT = 35;
