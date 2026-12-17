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
    name: "heavy Tailwind shadow utility",
    filePath: "src/apps/portal/ViolationHeavyShadow.tsx",
    code: `export function Bad() { return <div className="shadow-lg">x</div>; }`,
    expectRule: "relaymux-design/no-banned-visuals",
  },
  {
    name: "hardcoded rgba in arbitrary Tailwind shadow value",
    filePath: "src/apps/portal/ViolationShadowColor.tsx",
    code: `export function Bad() { return <div className="shadow-[0_1px_2px_rgba(15,23,42,0.04)]">x</div>; }`,
    expectRule: "relaymux-design/no-hardcoded-colors",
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
  {
    name: "token shadow-panel utility is allowed",
    filePath: "src/apps/portal/AllowedShadowPanel.tsx",
    code: `export function Good() { return <div className="shadow-panel">x</div>; }`,
    expectClean: true,
  },
  {
    name: "token shadow variable arbitrary value is allowed",
    filePath: "src/apps/portal/AllowedShadowVar.tsx",
    code: `export function Good() { return <div className="shadow-[var(--shadow-panel)]">x</div>; }`,
    expectClean: true,
  },
  {
    name: "sub-12px label text utility",
    filePath: "src/apps/portal/ViolationSmallText.tsx",
    code: `export function Bad() { return <span className="text-[11px]">x</span>; }`,
    expectRule: "relaymux-design/no-banned-visuals",
  },
  {
    name: "12px label text utility is allowed",
    filePath: "src/apps/portal/AllowedLabelText.tsx",
    code: `export function Good() { return <span className="text-[12px]">x</span>; }`,
    expectClean: true,
  },
];

let failed = 0;
for (const tc of cases) {
  const [result] = await eslint.lintText(tc.code, { filePath: tc.filePath });
  if (tc.expectClean) {
    const blocking = result.messages.filter((message) => message.severity === 2);
    if (blocking.length > 0) {
      console.error(
        `[eslint-self-test] FAIL "${tc.name}": expected clean, got: ${JSON.stringify(blocking.map((m) => m.ruleId))}`,
      );
      failed++;
    } else {
      console.log(`[eslint-self-test] PASS "${tc.name}" -> allowed`);
    }
    continue;
  }
  const matched = result.messages.some((message) => message.ruleId === tc.expectRule);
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
