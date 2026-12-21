import path from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig } from "@playwright/test";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "..");
const port = Number(process.env.PLAYWRIGHT_PORT || 18088);
const baseURL = `http://127.0.0.1:${port}`;

const brandSeed = JSON.stringify([
  {
    host: "kestrel.example.test",
    brandName: "Kestrel AI",
    subtitle: "Enterprise Inference Cloud",
    description: "Dedicated multi-model API fabric for engineering teams.",
    accentDark: "#3B82A6",
    accentLight: "#1F5A7A",
    defaultTheme: "light",
    apiBaseUrl: "https://api.kestrel.example.test/v1",
    commercialLicense: true,
  },
]);

const bin = process.env.RELAYMUX_BIN;
const serverCommand = bin
  ? `"${bin}" serve --addr 127.0.0.1:${port} --db-driver sqlite --db-dsn :memory:`
  : `go run ./cmd/server serve --addr 127.0.0.1:${port} --db-driver sqlite --db-dsn :memory:`;

const requestedBrowsers = (process.env.PLAYWRIGHT_BROWSERS || "chromium")
  .split(",")
  .map((b) => b.trim())
  .filter(Boolean);

const chromiumExecPath = process.env.PLAYWRIGHT_CHROMIUM_PATH?.trim() || undefined;

const projects = requestedBrowsers.flatMap((browserName) => {
  const launchOptions =
    browserName === "chromium" && chromiumExecPath
      ? { executablePath: chromiumExecPath }
      : undefined;

  return [
    {
      name: `${browserName}-desktop`,
      use: {
        browserName: browserName as "chromium" | "webkit" | "firefox",
        viewport: { width: 1440, height: 900 },
        ...(launchOptions ? { launchOptions } : {}),
      },
    },
    {
      name: `${browserName}-mobile`,
      use: {
        browserName: browserName as "chromium" | "webkit" | "firefox",
        viewport: { width: 390, height: 844 },
        isMobile: browserName === "chromium",
        hasTouch: true,
        ...(launchOptions ? { launchOptions } : {}),
      },
    },
  ];
});

export default defineConfig({
  testDir: "./e2e",
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  workers: 1,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  use: {
    baseURL,
    trace: "on-first-retry",
  },
  projects,
  webServer: {
    command: serverCommand,
    cwd: repoRoot,
    env: {
      ...process.env,
      RELAYMUX_BRAND_SEED_JSON: brandSeed,
      RELAYMUX_EGRESS_ALLOW_CIDRS: process.env.RELAYMUX_EGRESS_ALLOW_CIDRS || "127.0.0.1/32",
      RELAYMUX_ADMIN_EMAIL: process.env.RELAYMUX_ADMIN_EMAIL || "admin@relaymux.test",
      RELAYMUX_ADMIN_PASSWORD: process.env.RELAYMUX_ADMIN_PASSWORD || "AdminPass123!@#",
    },
    url: `${baseURL}/health`,
    reuseExistingServer: !process.env.CI,
    timeout: 60_000,
  },
});
