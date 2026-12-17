import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(__dirname, "..");

function extractKeyList(filePath, blockStartPattern) {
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
  return keys;
}

function assertNoDuplicateKeys(label, keys) {
  const seen = new Set();
  const duplicates = new Set();
  for (const key of keys) {
    if (seen.has(key)) duplicates.add(key);
    seen.add(key);
  }
  if (duplicates.size > 0) {
    console.error(`[i18n] Duplicate keys in ${label}: ${[...duplicates].join(", ")}`);
    process.exit(1);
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

function assertNoDuplicates(label, aKeys, bKeys) {
  const duplicates = [...aKeys].filter((k) => bKeys.has(k));
  if (duplicates.length > 0) {
    console.error(`[i18n] Duplicate keys in ${label}: ${duplicates.join(", ")}`);
    process.exit(1);
  }
}

const sharedEn = assertNoDuplicateKeys(
  "shared en",
  extractKeyList(path.join(root, "src/i18n/en.ts"), /export const en\s*=/),
);
const sharedZh = assertNoDuplicateKeys(
  "shared zh-CN",
  extractKeyList(path.join(root, "src/i18n/zh-CN.ts"), /export const zhCN[^=]*=/),
);
assertParity("shared/docs/portal", sharedEn, sharedZh);

const surfaceEn = assertNoDuplicateKeys(
  "docs/portal surface en",
  extractKeyList(path.join(root, "src/i18n/en-surface.ts"), /export const surfaceEn\s*=/),
);
const surfaceZh = assertNoDuplicateKeys(
  "docs/portal surface zh-CN",
  extractKeyList(path.join(root, "src/i18n/zh-surface.ts"), /export const surfaceZh[^=]*=/),
);
assertParity("docs/portal surface", surfaceEn, surfaceZh);
assertNoDuplicates("shared en vs surface en", sharedEn, surfaceEn);
assertNoDuplicates("shared zh-CN vs surface zh-CN", sharedZh, surfaceZh);

const adminDir = path.join(root, "src/apps/admin/i18n");
const adminCoreEn = assertNoDuplicateKeys(
  "admin-core en",
  extractKeyList(path.join(adminDir, "en-core.ts"), /export const adminEnCore\s*=/),
);
const adminCoreZh = assertNoDuplicateKeys(
  "admin-core zh-CN",
  extractKeyList(path.join(adminDir, "zh-core.ts"), /export const adminZhCore[^=]*=/),
);
const adminOpsEn = assertNoDuplicateKeys(
  "admin-ops en",
  extractKeyList(path.join(adminDir, "en-ops.ts"), /export const adminEnOps\s*=/),
);
const adminOpsZh = assertNoDuplicateKeys(
  "admin-ops zh-CN",
  extractKeyList(path.join(adminDir, "zh-ops.ts"), /export const adminZhOps[^=]*=/),
);

assertParity("admin-core", adminCoreEn, adminCoreZh);
assertParity("admin-ops", adminOpsEn, adminOpsZh);
assertNoDuplicates("admin en (core vs ops)", adminCoreEn, adminOpsEn);
assertNoDuplicates("admin zh-CN (core vs ops)", adminCoreZh, adminOpsZh);

const adminEn = new Set([...adminCoreEn, ...adminOpsEn]);
const adminZh = new Set([...adminCoreZh, ...adminOpsZh]);
assertParity("admin (combined)", adminEn, adminZh);
