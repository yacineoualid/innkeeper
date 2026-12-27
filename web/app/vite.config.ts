// SPDX-License-Identifier: AGPL-3.0-only

import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import type { ViteDevServer } from "vite";
import { defineConfig } from "vitest/config";

// During development, API calls go to a local innkeeper-core.
const core = process.env.INNKEEPER_CORE_URL ?? "http://127.0.0.1:8443";

// The page for paying is a page of its own (pay.html), as innkeeper-core serves it.
const payPage = {
  name: "innkeeper-pay-page",
  configureServer(server: ViteDevServer) {
    server.middlewares.use((req, _res, next) => {
      if (req.url && /^\/pay\/[^/.]*(\?|$)/.test(req.url)) req.url = "/pay.html";
      next();
    });
  },
};

export default defineConfig({
  plugins: [
    payPage,
    tanstackRouter({ target: "react", autoCodeSplitting: true }),
    react(),
    tailwindcss(),
  ],
  server: {
    proxy: {
      "/rpc": core,
      "/healthz": core,
      "/files": core,
      "/backups/download": core,
    },
  },
  build: {
    target: "es2023",
    rolldownOptions: { input: ["index.html", "pay.html"] },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test-setup.ts"],
  },
});
