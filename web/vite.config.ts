import fs from "node:fs";
import path from "node:path";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vite";

const DEFAULT_DEV_API_ORIGIN = "http://127.0.0.1:8080";
const DEV_FAVICON_SVG_DATA_URI =
  "data:image/svg+xml,%3Csvg%20xmlns%3D%22http%3A%2F%2Fwww.w3.org%2F2000%2Fsvg%22%20viewBox%3D%220%200%2016%2016%22%3E%3C%2Fsvg%3E";
// `/v1` also covers inference paths and signed `/v1/media/*` assets.
const DEV_PROXY_PATHS = [
  "/health",
  "/api",
  "/v1",
  "/llms.txt",
  "/openapi.json",
  "/mcp",
] as const;

function devFavicon(): Plugin {
  return {
    name: "relaymux-dev-favicon",
    apply: "serve",
    transformIndexHtml() {
      return [
        {
          tag: "link",
          attrs: {
            rel: "icon",
            type: "image/svg+xml",
            href: DEV_FAVICON_SVG_DATA_URI,
          },
          injectTo: "head-prepend",
        },
      ];
    },
  };
}

function preserveDistGitkeep(): Plugin {
  return {
    name: "relaymux-preserve-dist-gitkeep",
    closeBundle() {
      const distDir = path.resolve(__dirname, "dist");
      fs.mkdirSync(distDir, { recursive: true });
      fs.writeFileSync(path.join(distDir, ".gitkeep"), "");
    },
  };
}

function resolveDevApiOrigin(): string {
  const configured = process.env.RELAYMUX_DEV_API_ORIGIN?.trim();
  const origin = configured && configured.length > 0 ? configured : DEFAULT_DEV_API_ORIGIN;
  return origin.replace(/\/+$/, "");
}

export default defineConfig(({ command }) => {
  const devApiOrigin = resolveDevApiOrigin();
  const devProxy = Object.fromEntries(
    DEV_PROXY_PATHS.map((route) => [route, devApiOrigin]),
  );

  return {
    plugins: [react(), tailwindcss(), devFavicon(), preserveDistGitkeep()],
    resolve: {
      alias: {
        "@": path.resolve(__dirname, "src"),
      },
    },
    build: {
      outDir: "dist",
      emptyOutDir: true,
      sourcemap: false,
      rollupOptions: {
        output: {
          // Physically split docs, portal, and admin bundles so public/customer surfaces
          // never download or leak operator routing/procurement code.
          manualChunks(id) {
            const normalized = id.replace(/\\/g, "/");
            if (normalized.includes("/src/apps/admin/")) return "chunk-admin";
            if (normalized.includes("/src/apps/portal/")) return "chunk-portal";
            if (normalized.includes("/src/apps/docs/")) return "chunk-docs";
            if (normalized.includes("/src/apps/setup/")) return "chunk-setup";
            // Keep VisActor charts in their own lazy-loaded vendor chunk across all surfaces.
            if (
              normalized.includes("/node_modules/@visactor/") ||
              normalized.includes("/node_modules/.pnpm/@visactor+")
            ) {
              return "chunk-vischart";
            }
            if (normalized.includes("/node_modules/")) return "chunk-vendor";
            return undefined;
          },
        },
      },
    },
    ...(command === "serve"
      ? {
          server: {
            host: "127.0.0.1",
            port: 5177,
            strictPort: true,
            proxy: devProxy,
          },
        }
      : {}),
  };
});
