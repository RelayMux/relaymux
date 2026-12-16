import { ESLint } from "eslint";

const eslint = new ESLint();

const cases = [
  {
    name: "hardcoded hex color in JSX style",
    filePath: "src/apps/portal/ViolationHex.tsx",
    code: `export function Bad() { return <div style={{ color: "#ff00aa" }}>x</div>; }`,
    expectRule: "relaymux-design/no-hardcoded-colors",
  },
  {
    name: "raw Tailwind palette color class",
    filePath: "src/apps/docs/ViolationTailwind.tsx",
    code: `export function Bad() { return <div className="bg-purple-600 text-white">x</div>; }`,
    expectRule: "relaymux-design/no-hardcoded-colors",
  },
  {
    name: "CSS gradient utility class",
    filePath: "src/apps/admin/ViolationGradient.tsx",
    code: `export function Bad() { return <div className="bg-gradient-to-r p-4">x</div>; }`,
    expectRule: "relaymux-design/no-banned-visuals",
  },
  {
    name: "raw @radix-ui import inside business page",
    filePath: "src/apps/portal/ViolationRadix.tsx",
    code: `import * as Tabs from "@radix-ui/react-tabs";\nexport const X = Tabs.Root;`,
    expectRule: "relaymux-design/no-raw-third-party-primitives",
  },
  {
    name: "portal importing admin module",
    filePath: "src/apps/portal/ViolationLeak.tsx",
    code: `import AdminApp from "@/apps/admin/AdminApp";\nexport const X = AdminApp;`,
    expectRule: "no-restricted-imports",
  },
];

let failed = 0;
for (const tc of cases) {
  const [result] = await eslint.lintText(tc.code, { filePath: tc.filePath });
  const matched = result.messages.some((m) => m.ruleId === tc.expectRule);
  if (!matched) {
    console.error(
      `[eslint-self-test] FAIL "${tc.name}": expected rule "${tc.expectRule}", got: ${JSON.stringify(result.messages.map((m) => m.ruleId))}`,
    );
    failed++;
  } else {
    console.log(`[eslint-self-test] PASS "${tc.name}" -> blocked by ${tc.expectRule}`);
  }
}

if (failed > 0) {
  process.exit(1);
}
