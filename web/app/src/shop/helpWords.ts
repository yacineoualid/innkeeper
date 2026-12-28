// SPDX-License-Identifier: AGPL-3.0-only

import { PageSubject } from "@innkeeper/api";
import type { Language } from "./words.ts";

export interface HelpWords {
  title: string;
  find: string;
  look: string;
  found: (n: number, words: string) => string;
  nothing: (words: string) => string;
  none: string;
  all: string;
  customers: string;
  otherLanguage: string;
  helped: string;
  yes: string;
  no: string;
  thanks: string;
  more: string;
  ask: string;
  changed: (day: string) => string;
  subjects: Record<PageSubject, string>;
}

/** The words around the help pages (ADR-0055), in both languages. */
export const helpWords: Record<Language, HelpWords> = {
  en: {
    title: "Help",
    find: "What are you looking for?",
    look: "Look",
    found: (n, words) =>
      n === 1 ? `One page for “${words}”` : `${n} pages for “${words}”, the best first`,
    nothing: (words) => `There is nothing for “${words}”. Try another word, or look at all pages.`,
    none: "There are no help pages yet.",
    all: "All help pages",
    customers: "For customers",
    otherLanguage: "This page is there in this language only.",
    helped: "Did this page help you?",
    yes: "Yes",
    no: "No",
    thanks: "Thank you. We count that, and not who said so.",
    more: "It did not?",
    ask: "Ask us",
    changed: (day) => `Last changed on ${day}`,
    subjects: {
      [PageSubject.UNSPECIFIED]: "",
      [PageSubject.SITES]: "Websites",
      [PageSubject.EMAIL]: "Email",
      [PageSubject.DOMAINS]: "Domains",
      [PageSubject.DATA]: "Files, databases and backups",
      [PageSubject.BILLS]: "Bills and contracts",
      [PageSubject.ACCOUNT]: "Signing in, and people",
      [PageSubject.OTHER]: "More",
    },
  },
  de: {
    title: "Hilfe",
    find: "Was suchen Sie?",
    look: "Suchen",
    found: (n, words) =>
      n === 1 ? `Eine Seite zu „${words}“` : `${n} Seiten zu „${words}“, die beste zuerst`,
    nothing: (words) =>
      `Zu „${words}“ gibt es nichts. Versuchen Sie ein anderes Wort, oder sehen Sie alle Seiten an.`,
    none: "Es gibt noch keine Hilfeseiten.",
    all: "Alle Hilfeseiten",
    customers: "Für Kunden",
    otherLanguage: "Diese Seite gibt es nur in dieser Sprache.",
    helped: "Hat Ihnen diese Seite geholfen?",
    yes: "Ja",
    no: "Nein",
    thanks: "Danke. Wir zählen das, und nicht, wer es gesagt hat.",
    more: "Nicht geholfen?",
    ask: "Fragen Sie uns",
    changed: (day) => `Zuletzt geändert am ${day}`,
    subjects: {
      [PageSubject.UNSPECIFIED]: "",
      [PageSubject.SITES]: "Websites",
      [PageSubject.EMAIL]: "E-Mail",
      [PageSubject.DOMAINS]: "Domains",
      [PageSubject.DATA]: "Dateien, Datenbanken und Backups",
      [PageSubject.BILLS]: "Rechnungen und Verträge",
      [PageSubject.ACCOUNT]: "Anmelden, und andere Personen",
      [PageSubject.OTHER]: "Weiteres",
    },
  },
};
