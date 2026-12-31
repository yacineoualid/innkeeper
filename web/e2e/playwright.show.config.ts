// SPDX-License-Identifier: AGPL-3.0-only

import { fileURLToPath } from "node:url";
import { defineConfig, devices } from "@playwright/test";
import { settings } from "./lib/settings.ts";

const port = 5178;

/**
 * The checks of the show house (docs/testing.md): the console and the panel in a browser, with
 * answers that are made up. They need no server, and nothing of one is checked.
 */
export default defineConfig({
  testDir: "show",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: 0,
  timeout: 60_000,
  expect: { timeout: 10_000 },
  outputDir: "test-results/show",
  reporter: "list",
  use: {
    ...devices["Desktop Chrome"],
    viewport: { width: 1440, height: 900 },
    baseURL: `http://127.0.0.1:${port}`,
    locale: "en-GB",
    timezoneId: "Europe/Berlin",
    trace: "off",
    actionTimeout: 10_000,
    launchOptions: { executablePath: settings.chromium },
  },
  webServer: {
    command: `pnpm exec vite preview --config vite.show.config.ts --host 127.0.0.1 --port ${port} --strictPort`,
    // Another checkout, for pictures of what was there before.
    cwd: process.env.IK_SHOW_APP || fileURLToPath(new URL("../app", import.meta.url)),
    url: `http://127.0.0.1:${port}/`,
    reuseExistingServer: !process.env.CI,
  },
});
