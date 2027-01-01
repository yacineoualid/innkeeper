// SPDX-License-Identifier: AGPL-3.0-only

import { type FrontLanguage, frontLanguages, isFrontLanguage } from "./frontWords.ts";
import { bestLanguage } from "./languages.ts";

/** The language in an address, for the pages before the panel. */
export const languageIn = (search: Record<string, unknown>): { language?: FrontLanguage } => {
  const asked = search.language;
  return typeof asked === "string" && isFrontLanguage(asked) ? { language: asked } : {};
};

/** The first of some languages that there is, or the one that somebody reads best. */
export const frontLanguage = (...wanted: (string | undefined)[]): FrontLanguage =>
  wanted.find(isFrontLanguage) ?? (bestLanguage(frontLanguages) as FrontLanguage);
