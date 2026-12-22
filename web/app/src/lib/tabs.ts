// SPDX-License-Identifier: AGPL-3.0-only

/**
 * Opens a new tab at an address that the server must be asked for. The tab
 * opens on the click, before the request, so that browsers do not block it,
 * and gets no handle on the panel. Returns the address if the browser
 * blocked the tab all the same, to show as a link.
 */
export async function openInNewTab(address: () => Promise<string>): Promise<string | undefined> {
  const tab = window.open("", "_blank");
  if (tab) tab.opener = null;
  try {
    const href = await address();
    if (!tab) return href;
    tab.location.href = href;
    return undefined;
  } catch (e) {
    tab?.close();
    throw e;
  }
}
