import { ESLint } from "eslint";

const eslint = new ESLint();
const isolationRule = "no-restricted-imports";
const adminImports = [
  "@/apps/admin",
  "@/apps/admin/AdminApp",
  "../admin/AdminApp",
  "../../apps/admin/AdminApp",
  "../apps/admin/AdminApp",
  "../../admin/AdminApp",
  "../../../apps/admin/AdminApp",
];
const protectedFiles = [
  "src/apps/docs/Example.tsx",
  "src/apps/portal/nested/Example.tsx",
  "src/apps/setup/Example.tsx",
  "src/components/Example.tsx",
  "src/lib/nested/example.ts",
];
const cases = protectedFiles.flatMap((filePath) =>
  adminImports.map((source) => ({ filePath, source, blocked: true })),
);

cases.push(
  { filePath: "src/apps/admin/nested/Example.tsx", source: "../AdminApp" },
  { filePath: "src/apps/admin/Example.tsx", source: "@/apps/admin/AdminApp" },
  { filePath: "src/apps/portal/Example.tsx", source: "@/components/ui" },
  { filePath: "src/apps/docs/Example.tsx", source: "@/lib/brand" },
  { filePath: "src/apps/setup/Example.tsx", source: "@/components/ui" },
  { filePath: "src/apps/portal/Example.tsx", source: "@radix-ui/react-tabs" },
  { filePath: "src/components/ui/Example.tsx", source: "@radix-ui/react-dialog" },
  {
    filePath: "src/apps/setup/Example.tsx",
    code: `export function Example() {
      return <div
        className="bg-canvas bg-gradient-to-r shadow-lg"
        style={{ color: "#ff00aa", borderColor: "var(--text-primary)" }}
      />;
    }`,
  },
);

for (const { filePath, source, code, blocked } of cases) {
  const input = code ?? `import ${JSON.stringify(source)};`;
  const [result] = await eslint.lintText(input, { filePath });
  const [message] = result.messages;
  const passed = blocked
    ? result.messages.length === 1 && message.ruleId === isolationRule && message.severity === 2
    : result.messages.length === 0;

  if (!passed) {
    const expected = blocked ? `an error from ${isolationRule}` : "no diagnostics";
    const actual = result.messages.map(({ ruleId, message }) => `${ruleId ?? "ESLint"}: ${message}`);
    console.error(`[eslint-self-test] ${filePath} (${source ?? "custom styling"}): expected ${expected}, got ${actual.join("; ") || "none"}`);
    process.exitCode = 1;
  }
}

if (!process.exitCode) {
  console.log(`[eslint-self-test] Passed ${cases.length} white-label import and UI lint cases.`);
}
