import js from "@eslint/js";
import globals from "globals";
import reactHooks from "eslint-plugin-react-hooks";
import reactRefresh from "eslint-plugin-react-refresh";
import tseslint from "typescript-eslint";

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
    },
    rules: {
      ...reactHooks.configs.recommended.rules,
      "react-refresh/only-export-components": [
        "warn",
        { allowConstantExport: true, allowExportNames: ["useTheme", "useI18n", "useToast"] },
      ],
    },
  },
  {
    // Physical white-label isolation for public, customer, setup, and shared modules.
    files: [
      "src/apps/docs/**/*.{ts,tsx}",
      "src/apps/portal/**/*.{ts,tsx}",
      "src/apps/setup/**/*.{ts,tsx}",
      "src/components/**/*.{ts,tsx}",
      "src/lib/**/*.{ts,tsx}",
    ],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          patterns: [
            {
              regex: "^(?:@/apps/|(?:\\.\\./)+(?:apps/)?)admin",
              message:
                "White-label isolation violation: docs, portal, setup, and shared modules must never import from apps/admin.",
            },
          ],
        },
      ],
    },
  },
);
