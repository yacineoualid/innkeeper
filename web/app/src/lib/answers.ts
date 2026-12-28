// SPDX-License-Identifier: AGPL-3.0-only

import { PageSubject } from "@innkeeper/api";

/** What help pages are about, for the staff, in the order of the shop. */
export const pageSubjects: [PageSubject, string][] = [
  [PageSubject.SITES, "Websites"],
  [PageSubject.EMAIL, "Email"],
  [PageSubject.DOMAINS, "Domains"],
  [PageSubject.DATA, "Files, databases and backups"],
  [PageSubject.BILLS, "Bills and contracts"],
  [PageSubject.ACCOUNT, "Signing in, and people"],
  [PageSubject.OTHER, "More"],
];

/** The languages in which the staff write. */
export const pageLanguages: Record<string, string> = { en: "English", de: "German" };
