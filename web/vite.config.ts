import fs from "node:fs";
import path from "node:path";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vite";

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

export default defineConfig({
  plugins: [react(), tailwindcss(), preserveDistGitkeep()],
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
          if (normalized.includes("/node_modules/")) return "chunk-vendor";
          return undefined;
        },
      },
    },
  },
  server: {
    port: 5173,
    proxy: {
      "/health": "http://127.0.0.1:8080",
      "/api": "http://127.0.0.1:8080",
      "/llms.txt": "http://127.0.0.1:8080",
      "/openapi.json": "http://127.0.0.1:8080",
    },
  },
});
