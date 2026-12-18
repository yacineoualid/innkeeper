// SPDX-License-Identifier: AGPL-3.0-only

import { SiteState } from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";

/** Site names: 3 to 32 lowercase letters, digits and hyphens (ADR-0020). */
export const siteNamePattern = /^[a-z][a-z0-9-]{1,30}[a-z0-9]$/;

/** Why name cannot be a site's name, or undefined if it can. */
export function checkSiteName(name: string): string | undefined {
  if (name === "") return "Enter a name for the site.";
  if (!siteNamePattern.test(name)) {
    return "Use 3 to 32 lowercase letters, digits and hyphens, starting with a letter.";
  }
  return undefined;
}

const states: Record<SiteState, { label: string; tone: Tone; detail: string }> = {
  [SiteState.UNSPECIFIED]: { label: "Unknown", tone: "neutral", detail: "" },
  [SiteState.WAITING]: {
    label: "Waiting",
    tone: "neutral",
    detail: "Sites are not sent to servers yet; that comes with the next update.",
  },
};

/** A label, a tone and a sentence for a site's state. */
export function describeSiteState(state: SiteState): { label: string; tone: Tone; detail: string } {
  return states[state] ?? states[SiteState.UNSPECIFIED];
}
