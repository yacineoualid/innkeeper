// SPDX-License-Identifier: AGPL-3.0-only

import { paperLanguages } from "./billing.ts";

/** What a language calls itself: whoever looks for theirs reads that. */
export const ownName = (code: string) => (code === "de" ? "Deutsch" : "English");

/** The languages of the shop beside one of them. */
export const otherLanguages = (than: string) => paperLanguages.filter((l) => l.code !== than);

/**
 * The one of some languages that somebody reads best: the first of their browser's that is among
 * them, or the first of these.
 */
export function bestLanguage(
  there: readonly string[],
  reads: readonly string[] = navigator.languages,
): string {
  for (const wanted of reads) {
    const code = wanted.toLowerCase().split("-")[0] ?? "";
    if (there.includes(code)) return code;
  }
  return there[0] ?? "en";
}
