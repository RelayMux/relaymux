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
    name: "legacy @radix-ui import inside ui wrapper is banned",
    filePath: "src/components/ui/ViolationRadixUi.tsx",
    code: `import * as Dialog from "@radix-ui/react-dialog";\nexport const X = Dialog.Root;`,
    expectRule: "relaymux-design/no-raw-third-party-primitives",
  },
  {
    name: "raw @arco-design import inside business page",
    filePath: "src/apps/portal/ViolationArco.tsx",
    code: `import { Button } from "@arco-design/web-react";\nexport const X = Button;`,
    expectRule: "relaymux-design/no-raw-third-party-primitives",
  },
  {
    name: "raw @arco-design import inside shared shell component",
    filePath: "src/components/shell/ViolationArcoShell.tsx",
    code: `import { Layout } from "@arco-design/web-react";\nexport const X = Layout;`,
    expectRule: "relaymux-design/no-raw-third-party-primitives",
  },
  {
    name: "side-effect React 19 adapter import inside business page",
    filePath: "src/apps/admin/ViolationArcoAdapter.tsx",
    code: `import "@arco-design/web-react/es/_util/react-19-adapter";\nexport const X = 1;`,
    expectRule: "relaymux-design/no-raw-third-party-primitives",
  },
  {
    name: "deep @arco-design component import inside ui wrapper",
    filePath: "src/components/ui/ViolationArcoDeep.tsx",
    code: `import Button from "@arco-design/web-react/es/Button";\nexport const X = Button;`,
    expectRule: "relaymux-design/no-raw-third-party-primitives",
  },
  {
    name: "React 19 adapter import in non-provider ui module",
    filePath: "src/components/ui/ViolationArcoAdapterOther.tsx",
    code: `import "@arco-design/web-react/es/_util/react-19-adapter";\nexport const X = 1;`,
    expectRule: "relaymux-design/no-raw-third-party-primitives",
  },
  {
    name: "Arco import inside ui wrapper is allowed",
    filePath: "src/components/ui/AllowedArco.tsx",
    code: `import { Button } from "@arco-design/web-react";\nexport const X = Button;`,
    expectClean: true,
  },
  {
    name: "narrow React 19 adapter and locale imports inside arco-provider are allowed",
    filePath: "src/components/ui/arco-provider.tsx",
    code: `import "@arco-design/web-react/es/_util/react-19-adapter";\nimport enUS from "@arco-design/web-react/es/locale/en-US";\nimport zhCN from "@arco-design/web-react/es/locale/zh-CN";\nimport { ConfigProvider } from "@arco-design/web-react";\nexport const X = [ConfigProvider, enUS, zhCN];`,
    expectClean: true,
  },
  {
    name: "portal importing admin module",
    filePath: "src/apps/portal/ViolationLeak.tsx",
    code: `import AdminApp from "@/apps/admin/AdminApp";\nexport const X = AdminApp;`,
    expectRule: "no-restricted-imports",
  },
  {
    name: "legacy RelayMux token class is banned",
    filePath: "src/apps/portal/ViolationLegacyToken.tsx",
    code: `export function Bad() { return <div className="bg-canvas text-primary border-hairline rounded-control">x</div>; }`,
    expectRule: "relaymux-design/no-legacy-relaymux-tokens",
  },
  {
    name: "legacy RelayMux accent token class is banned",
    filePath: "src/apps/admin/ViolationLegacyAccent.tsx",
    code: `export function Bad() { return <div className="bg-accent-subtle border-accent-border text-accent">x</div>; }`,
    expectRule: "relaymux-design/no-legacy-relaymux-tokens",
  },
  {
    name: "legacy RelayMux CSS variable is banned",
    filePath: "src/apps/portal/ViolationLegacyVar.tsx",
    code: `export function Bad() { return <div style={{ color: "var(--text-primary)" }}>x</div>; }`,
    expectRule: "relaymux-design/no-legacy-relaymux-tokens",
  },
  {
    name: "arbitrary utility targeting legacy CSS variable is banned",
    filePath: "src/apps/portal/ViolationLegacyArbitraryVar.tsx",
    code: `export function Bad() { return <div className="bg-[var(--surface-panel)]">x</div>; }`,
    expectRule: "relaymux-design/no-legacy-relaymux-tokens",
  },
  {
    name: "direct .arco-* component selector override is banned",
    filePath: "src/components/ui/ViolationArcoSelector.tsx",
    code: `export function Bad() { return <div className="[&_.arco-statistic-title]:text-[12px]">x</div>; }`,
    expectRule: "relaymux-design/no-legacy-relaymux-tokens",
  },
  {
    name: "hardcoded legacy brand hex outside style is banned",
    filePath: "src/lib/brand.ts",
    code: `export const oldAccent = "#4C86C6";`,
    expectRule: "relaymux-design/no-hardcoded-colors",
  },
  {
    name: "native Arco token aliases are allowed",
    filePath: "src/apps/portal/AllowedArcoTokens.tsx",
    code: `export function Good() { return <div className="bg-arco-fill-1 text-arco-text-1 border-arco-border-2 rounded-arco-medium bg-arco-primary-6 text-arco-white">x</div>; }`,
    expectClean: true,
  },
  {
    name: "native Arco semantic signal aliases are allowed",
    filePath: "src/apps/portal/AllowedArcoSignals.tsx",
    code: `export function Good() { return <div className="bg-arco-success-light-1 text-arco-success-6 bg-arco-warning-light-2 text-arco-warning-6 bg-arco-danger-light-3 text-arco-danger-6">x</div>; }`,
    expectClean: true,
  },
  {
    name: "native Arco CSS variable color function is allowed",
    filePath: "src/apps/portal/AllowedArcoVarColor.tsx",
    code: `export function Good() { return <div style={{ color: "rgb(var(--primary-6))" }}>x</div>; }`,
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
