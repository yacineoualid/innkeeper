// SPDX-License-Identifier: AGPL-3.0-only

import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// During development, API calls go to a local innkeeper-core.
const core = process.env.INNKEEPER_CORE_URL ?? "http://127.0.0.1:8443";

export default defineConfig({
  plugins: [tanstackRouter({ target: "react", autoCodeSplitting: true }), react(), tailwindcss()],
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
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test-setup.ts"],
  },
});
