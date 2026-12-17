import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const webRoot = path.resolve(__dirname, "..");

const LEGACY_VAR_RE =
  /--(?:surface-[a-z0-9-]+|border-(?:hairline|strong)|text-(?:primary|secondary|tertiary|quaternary|on-accent)|signal-[a-z0-9-]+|brand-(?:accent(?:-[a-z0-9-]+)?|font-[a-z0-9-]+|radius-[a-z0-9-]+)|rm-raw-[a-z0-9-]+|shadow-panel)\b/i;
const ARCO_COLOR_FN_RE =
  /(?:rgba?|hsla?)\(\s*var\(\s*--[a-z0-9-]+\s*\)(?:\s*,\s*[\d.]+%?)?\s*\)/gi;
const HARDCODED_COLOR_RE =
  /#[0-9a-fA-F]{3,8}\b|(?<![A-Za-z0-9])(?:rgba?|hsla?|oklch|oklab|lab|lch)\s*\(/i;
const ARCO_INTERNAL_SELECTOR_RE = /\.arco-[a-z0-9-]+/i;

function walkCss(dir, out) {
  if (!fs.existsSync(dir)) return;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walkCss(full, out);
    } else if (entry.name.endsWith(".css")) {
      out.push(full);
    }
  }
}

const files = [];
walkCss(path.join(webRoot, "src"), files);
files.sort();

const violations = [];
for (const file of files) {
  const rel = path.relative(webRoot, file).replace(/\\/g, "/");
  const raw = fs.readFileSync(file, "utf8");
  const withoutNativeColorFns = raw.replace(ARCO_COLOR_FN_RE, "");
  if (LEGACY_VAR_RE.test(raw)) {
    violations.push(`${rel}: legacy RelayMux CSS variable`);
  }
  if (HARDCODED_COLOR_RE.test(withoutNativeColorFns)) {
    violations.push(`${rel}: hardcoded CSS color value`);
  }
  if (
    (rel.startsWith("src/styles/") || rel.startsWith("src/apps/")) &&
    ARCO_INTERNAL_SELECTOR_RE.test(raw)
  ) {
    violations.push(`${rel}: .arco-* selector override outside shared wrappers`);
  }
}

if (violations.length > 0) {
  console.error("[arco-ratchet] CSS visual contract violations:");
  for (const violation of violations) {
    console.error(`  - ${violation}`);
  }
  process.exit(1);
}

console.log(`[arco-ratchet] OK — scanned ${files.length} CSS files for legacy tokens/colors and page .arco-* overrides.`);
