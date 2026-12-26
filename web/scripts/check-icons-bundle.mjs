import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const webRoot = path.resolve(__dirname, "..");
const distDir = path.join(webRoot, "dist");
const assetsDir = path.join(distDir, "assets");
const noticesPath = path.join(webRoot, "THIRD_PARTY_NOTICES.md");
const registryAssetsPath = path.join(webRoot, "src/components/ui/brand-icon-assets.ts");
const pkgPath = path.join(webRoot, "package.json");

const MAX_REGISTERED_SVGS = 35;

const FORBIDDEN_CDN_PATTERNS = [
  "unpkg.com",
  "cdn.jsdelivr.net",
  "jsdelivr.net",
  "cdnjs.cloudflare.com",
  "icons.lobehub.com",
  "raw.githubusercontent.com",
  "esm.sh",
  "cdn.skypack.dev",
  "fonts.googleapis.com",
  "fonts.gstatic.com",
];

function fail(msg) {
  console.error(`[icons-bundle] FAIL: ${msg}`);
  process.exit(1);
}

// 1. Verify license notice and package declaration.
if (!fs.existsSync(pkgPath)) fail(`Missing ${pkgPath}`);
const pkg = JSON.parse(fs.readFileSync(pkgPath, "utf8"));
if (!pkg.dependencies?.["@lobehub/icons-static-svg"]) {
  fail('package.json dependencies missing "@lobehub/icons-static-svg"');
}

if (!fs.existsSync(noticesPath)) fail(`Missing ${noticesPath}`);
const notices = fs.readFileSync(noticesPath, "utf8");
for (const required of ["@lobehub/icons-static-svg", "MIT License", "Permission is hereby granted", "LobeHub"]) {
  if (!notices.includes(required)) {
    fail(`THIRD_PARTY_NOTICES.md missing required MIT notice text: "${required}"`);
  }
}

// 2. Verify explicit static ES imports only (no glob, no CDN URLs).
if (!fs.existsSync(registryAssetsPath)) fail(`Missing ${registryAssetsPath}`);
const registrySource = fs.readFileSync(registryAssetsPath, "utf8");
if (registrySource.includes("import.meta.glob")) {
  fail("brand-icon-assets.ts must not use import.meta.glob");
}
const importLines = registrySource
  .split(/\r?\n/)
  .filter((line) => /^\s*import\s+/.test(line));
const svgImports = [];
for (const line of importLines) {
  const match = line.match(/from\s+"(@lobehub\/icons-static-svg\/icons\/([a-z0-9-]+)\.svg)"/);
  if (!match) {
    fail(`Unexpected import in brand-icon-assets.ts (must be explicit individual SVG): ${line}`);
  }
  svgImports.push(match[2]);
}
if (svgImports.length === 0) {
  fail("No SVG imports found in brand-icon-assets.ts");
}
if (svgImports.length > MAX_REGISTERED_SVGS) {
  fail(`Too many SVG imports (${svgImports.length} > ${MAX_REGISTERED_SVGS})`);
}
const allowedSlugs = new Set(svgImports);

// 3. Verify built dist exists and inspect assets.
if (!fs.existsSync(distDir) || !fs.existsSync(assetsDir)) {
  fail(`Missing build output under ${assetsDir}. Run "pnpm run build" first.`);
}

const distFiles = [];
function walk(dir) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) walk(full);
    else distFiles.push(full);
  }
}
walk(distDir);

// Check zero external CDN references across all emitted JS/CSS/HTML files.
for (const file of distFiles) {
  if (!/\.(js|css|html|json|svg)$/i.test(file)) continue;
  const content = fs.readFileSync(file, "utf8");
  const lower = content.toLowerCase();
  const rel = path.relative(distDir, file).replace(/\\/g, "/");
  for (const host of FORBIDDEN_CDN_PATTERNS) {
    if (lower.includes(host)) {
      fail(`Forbidden external CDN reference "${host}" found in dist/${rel}`);
    }
  }
}

// Check emitted SVG files in dist/assets strictly match the registered imports.
const emittedSvgs = fs.readdirSync(assetsDir).filter((name) => name.toLowerCase().endsWith(".svg"));
if (emittedSvgs.length > svgImports.length) {
  fail(
    `Emitted SVG count (${emittedSvgs.length}) exceeds explicit imports (${svgImports.length}): ${emittedSvgs.join(", ")}`,
  );
}
for (const name of emittedSvgs) {
  const baseSlug = name.replace(/-[A-Za-z0-9_-]{8}\.svg$/i, "").replace(/\.svg$/i, "");
  if (!allowedSlugs.has(baseSlug)) {
    fail(`Unexpected unreferenced SVG in dist/assets: ${name} (slug: ${baseSlug})`);
  }
}

// Check inlined SVG data URIs stay bounded (only our explicit imports + tiny UI/favicon data URIs).
const uniqueDataUris = new Set();
for (const file of distFiles) {
  if (!/\.(js|css)$/i.test(file)) continue;
  const content = fs.readFileSync(file, "utf8");
  const matches = content.match(/data:image\/svg\+xml[^"`\\]+/g) ?? [];
  for (const m of matches) uniqueDataUris.add(m);
}
const maxDataUris = svgImports.length + 10; // small allowance for non-brand UI icons/CSS masks
if (uniqueDataUris.size > maxDataUris) {
  fail(
    `Suspiciously high inline SVG data URI count (${uniqueDataUris.size} > ${maxDataUris}); verify no full icon pack was bundled.`,
  );
}

console.log(
  `[icons-bundle] OK — ${svgImports.length} explicit SVG imports, ${emittedSvgs.length} emitted asset SVG(s), ${uniqueDataUris.size} inline SVG data URI(s), zero external CDN refs, MIT notice verified.`,
);
