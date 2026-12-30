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
 * - IK_SECOND_SERVER: how to run test/server/second.sh, which has a second
 *   server beside this one. Without it, no other server joins.
 * - IK_THIS_MACHINE: where the server finds the machine that runs the test, for
 *   the made-up provider of AI: 127.0.0.1 by default, if both are one.
 * - IK_TRUST: the hash of a public key (SPKI, SHA-256, base64). The browser
 *   trusts certificates that it signed: server.sh prints the test authority's.
 * - IK_HTTPS_AT: where to find port 443 of every host, such as
 *   127.0.0.1:9443, for a server that this machine reaches through a tunnel.
 *
 * And for the exit check alone:
 *
 * - IK_INSTALL_SECONDS: how long the installer took, which counts.
 * - IK_SITE_DOMAIN: a domain whose names all lead to the server, for the sites.
 *   Without it they get free names, as for somebody without a domain.
 * - IK_PUBLIC_IPV4: the server's address, if it does not find it by itself.
 * - IK_EXIT_REPORT: a file for the times, as a Markdown table.
 * - IK_THEN: a command to run afterwards, which restarts the server or
 *   updates Innkeeper. All that ran must then run again.
 * - IK_BACK: a command that waits until the server has started again. With it,
 *   the test turns disk limits on, and restarts the server from the console.
 * - IK_QUOTA_CHECK: how to run test/server/quotas.sh as root on the server.
 * - IK_UPDATES: how to run test/server/updates.sh there, beside the releases of
 *   test/server/releases.sh. With it, the test installs these from the console.
 *
 * And for the check of a full server:
 *
 * - IK_CROWD_CHECK: how to run test/server/crowd.sh as root on the server.
 * - IK_CROWD: how many projects it gets, 200 by default.
 *
 * And for the check of a host who moves with everything:
 *
 * - IK_MOVERS: how many accounts it has, 200 by default.
 */
const setupURL = process.env.IK_SETUP_URL ?? "";

export const settings = {
  setupURL,
  baseURL: setupURL ? new URL(setupURL).origin : "http://localhost:8443",
  systemCheck: (process.env.IK_SYSTEM_CHECK ?? "").trim(),
  secondServer: (process.env.IK_SECOND_SERVER ?? "").trim(),
  thisMachine: process.env.IK_THIS_MACHINE || "127.0.0.1",
  accountState: process.env.IK_ACCOUNT_STATE || "Ready",
  edgeState: process.env.IK_EDGE_STATE || "Ready",
  chromium: process.env.IK_CHROMIUM || undefined,
  browserArgs: [
    ...(process.env.IK_TRUST
      ? [`--ignore-certificate-errors-spki-list=${process.env.IK_TRUST}`]
      : []),
    ...(process.env.IK_HTTPS_AT
      ? [`--host-resolver-rules=MAP *:443 ${process.env.IK_HTTPS_AT}`]
      : []),
  ],
  httpsAt: process.env.IK_HTTPS_AT ?? "",
  installSeconds: Number(process.env.IK_INSTALL_SECONDS || 0),
  siteDomain: process.env.IK_SITE_DOMAIN ?? "",
  /** Where Docker's official images come from. */
  images: process.env.IK_IMAGES || "public.ecr.aws/docker/library",
  publicIPv4: process.env.IK_PUBLIC_IPV4 ?? "",
  exitReport: process.env.IK_EXIT_REPORT ?? "",
  // biome-ignore lint/suspicious/noThenProperty: nobody awaits the settings
  then: (process.env.IK_THEN ?? "").trim(),
  back: (process.env.IK_BACK ?? "").trim(),
  quotaCheck: (process.env.IK_QUOTA_CHECK ?? "").trim(),
  updates: (process.env.IK_UPDATES ?? "").trim(),
  crowd: Number(process.env.IK_CROWD || 200),
  crowdCheck: (process.env.IK_CROWD_CHECK ?? "").trim(),
  movers: Number(process.env.IK_MOVERS || 200),
};
