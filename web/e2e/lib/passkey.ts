// SPDX-License-Identifier: AGPL-3.0-only

import type { CDPSession, Page } from "@playwright/test";

/**
 * Gives the page a virtual authenticator, through the Chrome DevTools
 * Protocol: it makes discoverable passkeys, verifies the user and answers
 * every request without a prompt. Keep the returned session for as long as
 * the page needs its passkeys.
 */
export async function addVirtualAuthenticator(page: Page): Promise<CDPSession> {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("WebAuthn.enable");
  await cdp.send("WebAuthn.addVirtualAuthenticator", {
    options: {
      protocol: "ctap2",
      transport: "internal",
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  });
  return cdp;
}
