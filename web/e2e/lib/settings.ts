// SPDX-License-Identifier: AGPL-3.0-only

/**
 * What the tests need to know about the installation under test, from the
 * environment (docs/testing.md):
 *
 * - IK_SETUP_URL: the one-time setup link that the installer printed. The
 *   panel's address is taken from it.
 * - IK_SYSTEM_CHECK: the command that checks a hosting account on the
 *   server, such as "sudo test/server/account.sh". Without it the tests
 *   check only what the browser shows.
 * - IK_ACCOUNT_STATE: the state a new account should reach, "Ready" by
 *   default. A server without systemd reports "Degraded".
 * - IK_EDGE_STATE: the state the server's edge should reach once setup is
 *   finished, "Ready" by default. Where innkeeper-edge does not run, it is
 *   "Failed".
 * - IK_CHROMIUM: a Chromium to use instead of the one Playwright installed.
 */
const setupURL = process.env.IK_SETUP_URL ?? "";

export const settings = {
  setupURL,
  baseURL: setupURL ? new URL(setupURL).origin : "http://localhost:8443",
  systemCheck: (process.env.IK_SYSTEM_CHECK ?? "").trim(),
  accountState: process.env.IK_ACCOUNT_STATE || "Ready",
  edgeState: process.env.IK_EDGE_STATE || "Ready",
  chromium: process.env.IK_CHROMIUM || undefined,
};
