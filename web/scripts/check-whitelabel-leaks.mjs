import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const assetsDir = path.resolve(__dirname, "../dist/assets");

if (!fs.existsSync(assetsDir)) {
  console.error(`[whitelabel] Missing build directory: ${assetsDir}. Run "pnpm run build" first.`);
  process.exit(1);
}

const files = fs.readdirSync(assetsDir).filter((f) => f.endsWith(".js"));

const requiredChunks = ["chunk-docs-", "chunk-portal-", "chunk-admin-"];
for (const prefix of requiredChunks) {
  if (!files.some((f) => f.startsWith(prefix))) {
    console.error(
      `[whitelabel] Missing physically split chunk "${prefix}*.js". Found: ${files.join(", ")}`,
    );
    process.exit(1);
  }
}

const FORBIDDEN_TERMS = [
  "session_source",
  "session_id_header",
  "CommandCode",
  "Command Code",
  "cost_multiplier",
  "upstream_model",
  "encrypted_credentials",
  "monthly_fee_base",
  "provider_id",
  "storage_key",
  "webhook_secret",
  "settled_cost_micro",
  "allow_lossy_failover",
  "Providers & Egress",
  "CPA-Claude-Pool",
  "CN-Relay-Alpha",
  "Anthropic-Direct",
  "Fal-Multimodal",
  "Procurement Cost Mix",
  "Provider Settlement",
  "Margin Guard Blocks",
  "Attach Provider Route",
  "Upstream Cost",
  "Providers & Costs",
  "Margin Analytics",
];

let violations = 0;

for (const file of files) {
  // Admin chunk is exclusively loaded on /admin/*; vendor chunk is third-party libs.
  if (file.startsWith("chunk-admin-") || file.startsWith("chunk-vendor-")) {
    continue;
  }

  const content = fs.readFileSync(path.join(assetsDir, file), "utf8");
  for (const term of FORBIDDEN_TERMS) {
    if (content.includes(term)) {
      console.error(`[whitelabel] LEAK DETECTED in ${file}: forbidden internal term "${term}"`);
      violations++;
    }
  }
}

if (violations > 0) {
  console.error(`[whitelabel] Failed with ${violations} white-label isolation violation(s).`);
  process.exit(1);
}

console.log(
  `[whitelabel] OK — verified 3 physically split chunks (docs/portal/admin) and zero leaks across ${files.filter((f) => !f.startsWith("chunk-admin-") && !f.startsWith("chunk-vendor-")).length} public/portal/entry bundle(s).`,
);
