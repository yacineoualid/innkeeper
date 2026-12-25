// SPDX-License-Identifier: AGPL-3.0-only

import { defineConfig, devices } from "@playwright/test";
import { settings } from "./lib/settings.ts";

/**
 * End-to-end tests against an installed Innkeeper (docs/testing.md): the
 * browser test (first-server) and the exit check (exit). Each needs a new
 * server of its own. Their steps run one after another in one browser, because
 * each builds on the last.
 */
export default defineConfig({
  testDir: "tests",
  fullyParallel: false,
  workers: 1,
  retries: 0,
  forbidOnly: !!process.env.CI,
  timeout: 3 * 60_000,
  expect: { timeout: 15_000 },
  outputDir: "test-results",
  reporter: process.env.CI
    ? [["list"], ["html", { open: "never", outputFolder: "playwright-report" }]]
    : "list",
  use: {
    ...devices["Desktop Chrome"],
    baseURL: settings.baseURL,
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
    // A click on what never comes fails by itself, not with its whole test.
    actionTimeout: 30_000,
    launchOptions: { executablePath: settings.chromium, args: settings.browserArgs },
  },
});
