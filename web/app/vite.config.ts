// SPDX-License-Identifier: AGPL-3.0-only

import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import type { ViteDevServer } from "vite";
import { defineConfig } from "vitest/config";

// During development, API calls go to a local innkeeper-core.
const core = process.env.INNKEEPER_CORE_URL ?? "http://127.0.0.1:8443";

// The page for paying and the shop are pages of their own, as innkeeper-core serves them.
const ownPages = {
  name: "innkeeper-own-pages",
  configureServer(server: ViteDevServer) {
    server.middlewares.use((req, _res, next) => {
      if (req.url && /^\/pay\/[^/.]*(\?|$)/.test(req.url)) req.url = "/pay.html";
      if (req.url && /^\/store(\/[^.]*)?(\?|$)/.test(req.url)) req.url = "/shop.html";
      next();
    });
  },
};

export default defineConfig({
  plugins: [
    ownPages,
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
      "/picture": core,
    },
  },
  build: {
    target: "es2023",
    rolldownOptions: { input: ["index.html", "pay.html", "shop.html"] },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test-setup.ts"],
  },
});
