// SPDX-License-Identifier: AGPL-3.0-only

import { ReportKind } from "@innkeeper/api";
import type { CancelLanguage } from "./cancelWords.ts";

/** The kinds of reports, in the order in which people choose. */
export const reportKinds = [
  ReportKind.FALSE_PAGE,
  ReportKind.HARMFUL_FILES,
  ReportKind.ATTACK,
  ReportKind.COPYRIGHT,
  ReportKind.CHILD_ABUSE,
  ReportKind.LAW,
  ReportKind.OTHER,
] as const;
export type ReportKindChoice = (typeof reportKinds)[number];

/** What the page says on which anybody reports something that is hosted here. */
export interface ReportWords {
  title: string;
  intro: (host: string) => string;
  /** For a host who did not say their name. */
  us: string;
  link: string;
  kind: string;
  kinds: Record<ReportKindChoice, { label: string; hint: string }>;
  abuse: string;
  abuseHotline: string;
  where: string;
  whereHint: string;
  why: string;
  whyHint: string;
  work: string;
  workHint: string;
  postal: string;
  phone: string;
  notAllowed: string;
  mayAct: string;
  signature: string;
  name: string;
  nameHint: string;
  email: string;
  emailHint: string;
  believes: string;
  button: string;
  missing: Record<
    | "kind"
    | "where"
    | "why"
    | "believes"
    | "email"
    | "work"
    | "postal"
    | "phone"
    | "notAllowed"
    | "mayAct"
    | "signature",
    string
  >;
  failed: string;
  done: (number: string) => string;
  doneEmailed: (email: string) => string;
  doneNotEmailed: string;
  save: string;
  fileName: string;
  another: string;
  none: string;
  loading: string;
  reach: string;
  customers: string;
  authorities: string;
  languages: string;
  agent: string;
}

export const reportWords: Record<CancelLanguage, ReportWords> = {
  en: {
    title: "Report something",
    intro: (host) =>
      `Tell ${host} what is wrong with a website, a file or emails that come from here. You need no account for it.`,
    us: "us",
    link: "Report something",
    kind: "What is it?",
    kinds: {
      [ReportKind.FALSE_PAGE]: {
        label: "A false page",
        hint: "It passes itself off as a bank, a shop or somebody else, to get passwords or money.",
      },
      [ReportKind.HARMFUL_FILES]: {
        label: "Harmful files",
        hint: "Something there does harm to whoever opens it.",
      },
      [ReportKind.ATTACK]: {
        label: "Unwanted emails, or attacks",
        hint: "They come from a server here.",
      },
      [ReportKind.COPYRIGHT]: {
        label: "Somebody else’s work",
        hint: "Pictures, texts, music or programs, without the leave of whoever owns them.",
      },
      [ReportKind.CHILD_ABUSE]: {
        label: "Sexual abuse of children",
        hint: "You do not have to say who you are.",
      },
      [ReportKind.LAW]: { label: "Something else that is against the law", hint: "" },
      [ReportKind.OTHER]: { label: "Something else", hint: "" },
    },
    abuse:
      "Please do not copy or send what you saw: the address is enough. If a child is in danger now, tell the police at once.",
    abuseHotline: "You can also tell a hotline in your country",
    where: "Where is it?",
    whereHint:
      "One address on each line, just as your browser shows it, such as https://example.com/page.html.",
    why: "What is wrong with it?",
    whyHint: "Say what somebody has to look at to see it, and for emails, add their headers.",
    work: "Which work is it?",
    workHint: "Such as a title, or the address at which the original is.",
    postal: "Your address",
    phone: "Your telephone number",
    notAllowed:
      "I believe in good faith that neither the owner, nor their agent, nor the law allows this use.",
    mayAct:
      "The information in this report is accurate, and under penalty of perjury, I am authorized to act for the owner of the right.",
    signature: "Your full name, as your signature",
    name: "Your name",
    nameHint: "If you like. We do not tell the customer who sent the report.",
    email: "Your email address",
    emailHint: "We write there what we decide. Without it, you hear nothing more from us.",
    believes: "I believe that all of this is right and complete.",
    button: "Send the report",
    missing: {
      kind: "Choose what it is.",
      where: "Enter at least one address.",
      why: "Say what is wrong with it.",
      believes: "Confirm this, or correct your report first.",
      email: "Enter an address such as name@example.com.",
      work: "Say which work it is.",
      postal: "Enter your address.",
      phone: "Enter your telephone number.",
      notAllowed: "Confirm this.",
      mayAct: "Confirm this.",
      signature: "Enter your full name.",
    },
    failed: "That did not work",
    done: (number) => `Your report has arrived. Its number is ${number}.`,
    doneEmailed: (email) => `We look at it, and write to ${email} what we decide.`,
    doneNotEmailed: "We look at it. This is what you sent:",
    save: "Save it",
    fileName: "report.txt",
    another: "Report something else",
    none: "Nobody but its owner has anything on this server, so there is nothing to report here.",
    loading: "Loading…",
    reach: "Other ways to reach us",
    customers: "Customers, and everybody else",
    authorities: "Authorities of the EU and its countries",
    languages: "in",
    agent: "Copyright in the USA: our designated agent",
  },
  de: {
    title: "Etwas melden",
    intro: (host) =>
      `Sagen Sie ${host}, was mit einer Website, einer Datei oder E-Mails von hier nicht stimmt. Sie brauchen dafür kein Konto.`,
    us: "uns",
    link: "Etwas melden",
    kind: "Worum geht es?",
    kinds: {
      [ReportKind.FALSE_PAGE]: {
        label: "Eine gefälschte Seite",
        hint: "Sie gibt sich als Bank, als Shop oder als jemand anderes aus, um an Passwörter oder Geld zu kommen.",
      },
      [ReportKind.HARMFUL_FILES]: {
        label: "Schädliche Dateien",
        hint: "Etwas dort schadet allen, die es öffnen.",
      },
      [ReportKind.ATTACK]: {
        label: "Unerwünschte E-Mails oder Angriffe",
        hint: "Sie kommen von einem Server hier.",
      },
      [ReportKind.COPYRIGHT]: {
        label: "Das Werk eines anderen",
        hint: "Bilder, Texte, Musik oder Programme, ohne dass der Inhaber der Rechte zugestimmt hat.",
      },
      [ReportKind.CHILD_ABUSE]: {
        label: "Sexueller Missbrauch von Kindern",
        hint: "Sie müssen nicht sagen, wer Sie sind.",
      },
      [ReportKind.LAW]: { label: "Etwas anderes, das gegen das Gesetz verstößt", hint: "" },
      [ReportKind.OTHER]: { label: "Etwas anderes", hint: "" },
    },
    abuse:
      "Bitte kopieren oder verschicken Sie nicht, was Sie gesehen haben: Die Adresse genügt. Ist ein Kind jetzt in Gefahr, sagen Sie es sofort der Polizei.",
    abuseHotline: "Sie können es auch einer Beschwerdestelle in Ihrem Land sagen",
    where: "Wo ist es?",
    whereHint:
      "Eine Adresse in jeder Zeile, genau wie Ihr Browser sie zeigt, zum Beispiel https://example.com/seite.html.",
    why: "Was stimmt damit nicht?",
    whyHint:
      "Sagen Sie, worauf man achten muss, um es zu sehen. Bei E-Mails fügen Sie deren Kopfzeilen an.",
    work: "Um welches Werk geht es?",
    workHint: "Zum Beispiel ein Titel, oder die Adresse, unter der das Original ist.",
    postal: "Ihre Anschrift",
    phone: "Ihre Telefonnummer",
    notAllowed:
      "Ich glaube in gutem Glauben, dass weder der Inhaber der Rechte noch sein Vertreter noch das Gesetz diese Nutzung erlaubt.",
    mayAct:
      "Die Angaben in dieser Meldung sind richtig, und ich versichere unter Strafandrohung für Meineid, dass ich für den Inhaber des Rechts handeln darf.",
    signature: "Ihr voller Name als Unterschrift",
    name: "Ihr Name",
    nameHint: "Wenn Sie möchten. Wir sagen dem Kunden nicht, von wem die Meldung kommt.",
    email: "Ihre E-Mail-Adresse",
    emailHint:
      "Dorthin schreiben wir, wie wir entscheiden. Ohne sie hören Sie nichts mehr von uns.",
    believes: "Ich glaube, dass alle diese Angaben richtig und vollständig sind.",
    button: "Meldung absenden",
    missing: {
      kind: "Wählen Sie, worum es geht.",
      where: "Geben Sie mindestens eine Adresse ein.",
      why: "Sagen Sie, was damit nicht stimmt.",
      believes: "Bestätigen Sie das, oder berichtigen Sie zuerst Ihre Meldung.",
      email: "Geben Sie eine Adresse wie name@example.com ein.",
      work: "Sagen Sie, um welches Werk es geht.",
      postal: "Geben Sie Ihre Anschrift ein.",
      phone: "Geben Sie Ihre Telefonnummer ein.",
      notAllowed: "Bestätigen Sie das.",
      mayAct: "Bestätigen Sie das.",
      signature: "Geben Sie Ihren vollen Namen ein.",
    },
    failed: "Das hat nicht geklappt",
    done: (number) => `Ihre Meldung ist angekommen. Sie hat die Nummer ${number}.`,
    doneEmailed: (email) => `Wir sehen sie uns an und schreiben an ${email}, wie wir entscheiden.`,
    doneNotEmailed: "Wir sehen sie uns an. Das haben Sie geschickt:",
    save: "Speichern",
    fileName: "meldung.txt",
    another: "Noch etwas melden",
    none: "Auf diesem Server hat niemand außer seinem Besitzer etwas. Hier gibt es nichts zu melden.",
    loading: "Wird geladen…",
    reach: "So erreichen Sie uns auch",
    customers: "Kunden und alle anderen",
    authorities: "Behörden der EU und ihrer Länder",
    languages: "auf",
    agent: "Urheberrecht in den USA: unser Vertreter (designated agent)",
  },
};
