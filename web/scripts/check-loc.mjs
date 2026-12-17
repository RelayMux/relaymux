import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const webRoot = path.resolve(__dirname, "..");

const MAX_LOC = 600;
const SCAN_ROOTS = ["src/apps", "src/components", "src/lib", "src/i18n"];
const ALLOWED_EXTENSIONS = new Set([".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".css"]);

// Explicit allowlist for temporary >600 LOC production files (must stay empty unless justified).
const ALLOWLIST = new Map();

const GENERATED_PATTERN = /Code generated .* DO NOT EDIT\.|@generated/;

function isTestFile(filename) {
  return /\.(test|spec)\.[a-z]+$/i.test(filename);
}

function countLines(raw) {
  if (raw.length === 0) return 0;
  const normalized = raw.replace(/\r\n/g, "\n").replace(/\n$/, "");
  if (normalized.length === 0) return 0;
  return normalized.split("\n").length;
}

function walkFiles(dir, out) {
  if (!fs.existsSync(dir)) return;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walkFiles(full, out);
      continue;
    }
    const ext = path.extname(entry.name);
    if (!ALLOWED_EXTENSIONS.has(ext) || isTestFile(entry.name)) {
      continue;
    }
    out.push(full);
  }
}

const files = [];
for (const relRoot of SCAN_ROOTS) {
  walkFiles(path.join(webRoot, relRoot), files);
}
files.sort();

if (files.length === 0) {
  console.error("[loc] Failed: no production frontend files found to scan.");
  process.exit(1);
}

const violations = [];
let maxSeen = 0;
let maxFile = "";
let checked = 0;

for (const file of files) {
  const raw = fs.readFileSync(file, "utf8");
  const header = raw.slice(0, 512);
  if (GENERATED_PATTERN.test(header)) {
    continue;
  }
  const rel = path.relative(webRoot, file).replace(/\\/g, "/");
  const limit = ALLOWLIST.get(rel) ?? MAX_LOC;
  const loc = countLines(raw);
  checked++;
  if (loc > maxSeen) {
    maxSeen = loc;
    maxFile = rel;
  }
  if (loc > limit) {
    violations.push(`${rel}: ${loc} LOC (limit ${limit})`);
  }
}

if (violations.length > 0) {
  console.error("[loc] Frontend production file LOC ceiling exceeded:");
  for (const v of violations) {
    console.error(`  - ${v}`);
  }
  process.exit(1);
}

console.log(
  `[loc] OK — checked ${checked} production files under ${SCAN_ROOTS.join(" & ")} (max: ${maxSeen}/${MAX_LOC} LOC in ${maxFile}).`,
);
