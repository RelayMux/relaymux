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

function extractModuleKeys(filePath) {
  const src = fs.readFileSync(filePath, "utf8");
  const exportRe = /export\s+const\s+[A-Za-z_$][A-Za-z0-9_$]*\s*(?::[^=]+)?=\s*\{/g;
  const startMatch = exportRe.exec(src);
  if (!startMatch) {
    throw new Error(`Could not locate an exported dictionary object in ${filePath}`);
  }
  const openIdx = startMatch.index + startMatch[0].lastIndexOf("{");
  if (openIdx === -1) {
    throw new Error(`Malformed exported dictionary in ${filePath}`);
  }
  let depth = 0;
  let quote = null;
  let escaped = false;
  let closeIdx = -1;
  for (let i = openIdx; i < src.length; i += 1) {
    const ch = src[i];
    if (quote) {
      if (escaped) {
        escaped = false;
      } else if (ch === "\\") {
        escaped = true;
      } else if (ch === quote) {
        quote = null;
      }
      continue;
    }
    if (ch === '"' || ch === "'" || ch === "`") {
      quote = ch;
      continue;
    }
    if (ch === "/" && src[i + 1] === "/") {
      const newline = src.indexOf("\n", i + 2);
      if (newline === -1) break;
      i = newline;
      continue;
    }
    if (ch === "/" && src[i + 1] === "*") {
      const endComment = src.indexOf("*/", i + 2);
      if (endComment === -1) break;
      i = endComment + 1;
      continue;
    }
    if (ch === "{") depth += 1;
    else if (ch === "}") {
      depth -= 1;
      if (depth === 0) {
        closeIdx = i;
        break;
      }
    }
  }
  if (closeIdx === -1) {
    throw new Error(`Unterminated exported dictionary in ${filePath}`);
  }
  const body = src.slice(openIdx + 1, closeIdx);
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

function discoverPairModules(dir, label) {
  if (!fs.existsSync(dir)) {
    console.error(`[i18n] Missing ${label} i18n directory: ${dir}`);
    process.exit(1);
  }
  const files = fs.readdirSync(dir);
  const enFiles = files.filter((file) => /^en-[A-Za-z0-9_-]+\.ts$/.test(file)).sort();
  const zhFiles = files
    .filter((file) => /^zh-[A-Za-z0-9_-]+\.ts$/.test(file) && file !== "zh-CN.ts")
    .sort();
  const enNames = new Set(enFiles.map((file) => file.slice(3, -3)));
  const zhNames = new Set(zhFiles.map((file) => file.slice(3, -3)));
  const missingZh = [...enNames].filter((name) => !zhNames.has(name)).sort();
  const missingEn = [...zhNames].filter((name) => !enNames.has(name)).sort();
  if (missingZh.length > 0 || missingEn.length > 0) {
    console.error(`[i18n] Unpaired ${label} dictionary modules:`);
    if (missingZh.length) console.error(`  Missing zh-<name>.ts for: ${missingZh.join(", ")}`);
    if (missingEn.length) console.error(`  Missing en-<name>.ts for: ${missingEn.join(", ")}`);
    process.exit(1);
  }
  return [...enNames].sort();
}

function checkPairModules(dir, label, names, sharedEn = null, sharedZh = null) {
  const enAll = new Set();
  const zhAll = new Set();
  for (const name of names) {
    const enPath = path.join(dir, `en-${name}.ts`);
    const zhPath = path.join(dir, `zh-${name}.ts`);
    const enKeys = assertNoDuplicateKeys(`${label}-${name} en`, extractModuleKeys(enPath));
    const zhKeys = assertNoDuplicateKeys(`${label}-${name} zh-CN`, extractModuleKeys(zhPath));
    assertParity(`${label}-${name}`, enKeys, zhKeys);
    assertNoDuplicates(`${label} en (${name} vs other modules)`, enKeys, enAll);
    assertNoDuplicates(`${label} zh-CN (${name} vs other modules)`, zhKeys, zhAll);
    if (sharedEn) assertNoDuplicates(`shared en vs ${label}-${name} en`, sharedEn, enKeys);
    if (sharedZh) assertNoDuplicates(`shared zh-CN vs ${label}-${name} zh-CN`, sharedZh, zhKeys);
    for (const key of enKeys) enAll.add(key);
    for (const key of zhKeys) zhAll.add(key);
  }
  assertParity(`${label} (combined)`, enAll, zhAll);
  return { enAll, zhAll };
}

const i18nDir = path.join(root, "src/i18n");
const i18nModules = discoverPairModules(i18nDir, "i18n");
if (i18nModules.length > 0) {
  const { enAll, zhAll } = checkPairModules(i18nDir, "i18n", i18nModules, sharedEn, sharedZh);
  assertNoDuplicates("shared en vs i18n combined en", sharedEn, enAll);
  assertNoDuplicates("shared zh-CN vs i18n combined zh-CN", sharedZh, zhAll);
  console.log(`[i18n] Shared modules discovered and verified: ${i18nModules.join(", ")}`);
}

const adminDir = path.join(root, "src/apps/admin/i18n");
const adminModules = discoverPairModules(adminDir, "admin");
if (adminModules.length === 0) {
  console.error("[i18n] No admin dictionary module pairs discovered.");
  process.exit(1);
}
checkPairModules(adminDir, "admin", adminModules);
console.log(`[i18n] Admin modules discovered and verified: ${adminModules.join(", ")}`);
