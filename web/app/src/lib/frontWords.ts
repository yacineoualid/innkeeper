// SPDX-License-Identifier: AGPL-3.0-only

/** The languages of what people see before the panel. */
export type FrontLanguage = "en" | "de";

export const frontLanguages = ["en", "de"] as const;

export const isFrontLanguage = (s: string | null | undefined): s is FrontLanguage =>
  s === "de" || s === "en";

/** Addresses keep the language in which somebody reads. */
export const at = (path: string, language: FrontLanguage) => `${path}?language=${language}`;

/** What stands around each page that strangers see. */
export interface FrontWords {
  start: string;
  menu: string;
  domains: string;
  help: string;
  news: string;
  status: string;
  signIn: string;
  /** The law has words of its own for these two: see § 312k and § 356a BGB. */
  cancel: string;
  withdraw: string;
  /** Leads to where anybody reports something that is hosted here. */
  report: string;
  /** In front of an email address. */
  questions: string;
  runsOn: string;
  foot: string;
  theme: string;
  themes: Record<"system" | "light" | "dark", string>;
}

export const frontWords: Record<FrontLanguage, FrontWords> = {
  en: {
    start: "To the start",
    menu: "Menu",
    domains: "Domains",
    help: "Help",
    news: "News",
    status: "Status",
    signIn: "Sign in",
    cancel: "Cancel a contract",
    withdraw: "Withdraw from contract here",
    report: "Report something",
    questions: "Questions?",
    runsOn: "Runs on",
    foot: "Who we are, and your rights",
    theme: "Colour theme",
    themes: { system: "System", light: "Light", dark: "Dark" },
  },
  de: {
    start: "Zum Anfang",
    menu: "Menü",
    domains: "Domains",
    help: "Hilfe",
    news: "Neuigkeiten",
    status: "Status",
    signIn: "Anmelden",
    cancel: "Verträge hier kündigen",
    withdraw: "Vertrag widerrufen",
    report: "Etwas melden",
    questions: "Fragen?",
    runsOn: "Läuft mit",
    foot: "Wer wir sind, und Ihre Rechte",
    theme: "Farben",
    themes: { system: "Wie das Gerät", light: "Hell", dark: "Dunkel" },
  },
};
