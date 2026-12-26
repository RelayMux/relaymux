import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const assetsPath = path.resolve(__dirname, "../src/components/ui/brand-icon-assets.ts");
const clientsPath = path.resolve(__dirname, "../src/components/ui/brand-icon-clients.ts");
const registryPath = path.resolve(__dirname, "../src/components/ui/brand-icon-registry.ts");

// Smoke-check vendor & client regex/mapping invariants by loading compiled JS rules.
// Uses pure Node (no external runner required).
const assetsSrc = fs.readFileSync(assetsPath, "utf8");
const clientsSrc = fs.readFileSync(clientsPath, "utf8");
const registrySrc = fs.readFileSync(registryPath, "utf8");

assert.ok(assetsSrc.includes("@lobehub/icons-static-svg (MIT License)"), "MIT attribution missing in brand-icon-assets.ts");
assert.ok(!assetsSrc.includes("import.meta.glob"), "glob import forbidden");
assert.ok(!/https?:\/\/(?!github\.com\/lobehub\/lobe-icons)/.test(assetsSrc), "external CDN URL forbidden");

// Verify every imported SVG actually exists in node_modules.
const svgDir = path.resolve(__dirname, "../node_modules/@lobehub/icons-static-svg/icons");
const imports = [...assetsSrc.matchAll(/from\s+"@lobehub\/icons-static-svg\/icons\/([^"]+)"/g)].map((m) => m[1]);
assert.ok(imports.length >= 25 && imports.length <= 35, `unexpected SVG import count: ${imports.length}`);
for (const file of imports) {
  assert.ok(fs.existsSync(path.join(svgDir, file)), `missing SVG asset: ${file}`);
}

// Reconstruct client alias map and verify strict separation.
const aliasEntries = [...clientsSrc.matchAll(/"?([a-z0-9_-]+)"?\s*:\s*"([a-z0-9-]+)"/g)].map((m) => [m[1], m[2]]);
const clientMap = new Map(aliasEntries);
for (const id of [
  "claude-code", "codex-cli", "cursor", "cherry-studio",
  "openai-sdk", "anthropic-sdk", "gemini-sdk", "cline", "opencode", "mcp", "curl",
]) {
  assert.ok(clientMap.has(id), `missing client icon mapping for "${id}"`);
}
assert.equal(clientMap.get("deepseek"), undefined, "model vendor must not leak into client mapping");

// Reconstruct vendor rules from registrySrc (unescaping JS string literal escapes)
// and verify positive + negative cases.
const ruleEntries = [...registrySrc.matchAll(/\{\s*id:\s*"([a-z0-9-]+)",\s*pattern:\s*token\("((?:[^"\\]|\\.)+)"\)\s*\}/g)];
assert.ok(ruleEntries.length >= 20, `expected >= 20 vendor rules, got ${ruleEntries.length}`);
const B = "(?:^|[\\s/_.:-])";
const E = "(?:$|[\\s/_.:-])";
const rules = ruleEntries.map(([, id, expr]) => ({
  id,
  pattern: new RegExp(`${B}(?:${JSON.parse(`"${expr}"`)})${E}`, "i"),
}));
const resolveVendor = (input) => {
  for (const r of rules) if (r.pattern.test(input)) return r.id;
  return null;
};

const positives = [
  ["gpt-4o", "openai"],
  ["openai/o3-mini", "openai"],
  ["o1-preview", "openai"],
  ["o4-mini", "openai"],
  ["whisper-1", "openai"],
  ["tts-1-hd", "openai"],
  ["claude-3-7-sonnet", "claude"],
  ["anthropic/claude-opus-4", "claude"],
  ["gemini-2.5-pro", "gemini"],
  ["imagen-3.0-generate", "google"],
  ["veo-2.0-generate", "google"],
  ["deepseek-r1", "deepseek"],
  ["qwen2.5-72b-instruct", "qwen"],
  ["wan2.1-t2v", "qwen"],
  ["doubao-1-5-pro", "doubao"],
  ["seed-1-6", "doubao"],
  ["volcengine-audio-v1", "volcengine"],
  ["MiniMax-Text-01", "minimax"],
  ["hailuo-02", "hailuo"],
  ["kling-v2", "kling"],
  ["glm-4.5", "zhipu"],
  ["zhipu/chatglm", "zhipu"],
  ["meta-llama/llama-3.3-70b", "meta"],
  ["codestral-latest", "mistral"],
  ["mistral-large", "mistral"],
  ["grok-3", "grok"],
  ["xai/custom", "xai"],
  ["flux-1.1-pro", "flux"],
  ["bfl/fill", "bfl"],
  ["kimi-k2", "kimi"],
  ["moonshot-v1-8k", "moonshot"],
  ["stepfun/step-2", "stepfun"],
  ["hunyuan-turbo", "hunyuan"],
  ["ernie-4.5", "baidu"],
  ["vidu-q1", "vidu"],
  ["elevenlabs/multilingual-v2", "elevenlabs"],
  ["cohere/command-r-plus", "cohere"],
  ["sonar-pro", "perplexity"],
];

for (const [modelId, expected] of positives) {
  assert.equal(resolveVendor(modelId), expected, `expected ${modelId} -> ${expected}`);
}

const negatives = [
  "unknown-model-xyz",
  "m6-alpha-llm",
  "custom-foo-v1",
  "video-pro-1",
  "photo-4k",
  "audio-3d",
];
for (const modelId of negatives) {
  assert.equal(resolveVendor(modelId), null, `expected ${modelId} -> null (fallback)`);
}

console.log(
  `[test-brand-icons] OK — verified ${imports.length} SVG assets, ${positives.length} positive vendor cases, ${negatives.length} fallback cases, and ${clientMap.size} client aliases.`,
);
