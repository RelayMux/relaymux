import js from "@eslint/js";
import globals from "globals";
import reactHooks from "eslint-plugin-react-hooks";
import reactRefresh from "eslint-plugin-react-refresh";
import tseslint from "typescript-eslint";
import { relaymuxDesignPlugin } from "./eslint/relaymux-design-rules.mjs";

export default tseslint.config(
  {
    ignores: ["dist/**", "node_modules/**", "playwright-report/**", "test-results/**"],
  },
  {
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    files: ["src/**/*.{ts,tsx}"],
    languageOptions: {
      ecmaVersion: 2022,
      globals: globals.browser,
    },
    plugins: {
      "react-hooks": reactHooks,
      "react-refresh": reactRefresh,
      "relaymux-design": relaymuxDesignPlugin,
    },
    rules: {
      ...reactHooks.configs.recommended.rules,
      "react-refresh/only-export-components": [
        "warn",
        { allowConstantExport: true, allowExportNames: ["useTheme", "useI18n", "useToast"] },
      ],
      "relaymux-design/no-hardcoded-colors": "error",
      "relaymux-design/no-banned-visuals": "error",
      "relaymux-design/no-legacy-relaymux-tokens": "error",
    },
  },
  {
    // Arco imports are centralized in src/components/ui/* wrappers (plus the narrow
    // React 19 adapter/locale path inside arco-provider.tsx); business and shared
    // views must compose through @/components/ui/*.
    files: ["src/**/*.{ts,tsx}"],
    plugins: {
      "relaymux-design": relaymuxDesignPlugin,
    },
    rules: {
      "relaymux-design/no-raw-third-party-primitives": "error",
    },
  },
  {
    // Physical white-label isolation: docs, portal, and shared modules must never import admin code.
    files: [
      "src/apps/docs/**/*.{ts,tsx}",
      "src/apps/portal/**/*.{ts,tsx}",
      "src/components/**/*.{ts,tsx}",
      "src/lib/**/*.{ts,tsx}",
    ],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          patterns: [
            {
              group: ["@/apps/admin*", "../admin*", "../../apps/admin*"],
              message:
                "White-label isolation violation: public docs, customer portal, and shared modules must never import from apps/admin.",
            },
          ],
        },
      ],
    },
  },
);
