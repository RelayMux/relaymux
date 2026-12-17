import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(__dirname, "..");

function extractKeys(filePath, blockStartPattern) {
  const src = fs.readFileSync(filePath, "utf8");
  const startMatch = src.match(blockStartPattern);
  if (!startMatch || startMatch.index === undefined) {
    throw new Error(`Could not locate dictionary block in ${filePath}`);
  }
  const slice = src.slice(startMatch.index);
  const openIdx = slice.indexOf("{");
  const closeIdx = slice.indexOf("};", openIdx);
  const closeConstIdx = slice.indexOf("} as const;", openIdx);
  const endIdx =
    closeIdx !== -1 && closeConstIdx !== -1
      ? Math.min(closeIdx, closeConstIdx)
      : Math.max(closeIdx, closeConstIdx);
  if (openIdx === -1 || endIdx === -1) {
    throw new Error(`Malformed dictionary object in ${filePath}`);
  }
  const body = slice.slice(openIdx + 1, endIdx);
  const keys = [];
  const keyRe = /^\s*(?:"([^"]+)"|([A-Za-z0-9_]+))\s*:/gm;
  let m;
  while ((m = keyRe.exec(body)) !== null) {
    keys.push(m[1] ?? m[2]);
  }
  return new Set(keys);
}

function assertParity(label, aKeys, bKeys) {
  const missingInB = [...aKeys].filter((k) => !bKeys.has(k));
  const missingInA = [...bKeys].filter((k) => !aKeys.has(k));
  if (missingInB.length > 0 || missingInA.length > 0) {
    console.error(`[i18n] Key mismatch in ${label}:`);
    if (missingInB.length) console.error(`  Missing in zh-CN: ${missingInB.join(", ")}`);
    if (missingInA.length) console.error(`  Missing in en:    ${missingInA.join(", ")}`);
    process.exit(1);
  }
  console.log(`[i18n] OK — ${label}: ${aKeys.size} keys matched 100% (en <-> zh-CN).`);
}

const sharedEn = extractKeys(path.join(root, "src/i18n/en.ts"), /export const en\s*=/);
const sharedZh = extractKeys(path.join(root, "src/i18n/zh-CN.ts"), /export const zhCN[^=]*=/);
assertParity("shared/docs/portal", sharedEn, sharedZh);

const adminEn = extractKeys(
  path.join(root, "src/apps/admin/i18n/en.ts"),
  /export const adminEn\s*=/,
);
const adminZh = extractKeys(
  path.join(root, "src/apps/admin/i18n/zh-CN.ts"),
  /export const adminZhCN[^=]*=/,
);
assertParity("admin", adminEn, adminZh);
