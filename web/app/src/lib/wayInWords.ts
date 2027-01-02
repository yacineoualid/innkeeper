// SPDX-License-Identifier: AGPL-3.0-only

import type { FrontLanguage } from "./frontWords.ts";

/** What the doors into the panel say: signing in, lost passkeys, an invitation. */
export interface WayInWords {
  hello: string;
  /** What is behind the door. */
  behind: (host: string) => string;
  signIn: string;
  lost: string;
  unsupported: string;
  noAdmin: string;
  toSetup: string;
  what: string;
  whatText: string;
  notYet: string;
  offer: string;
  moment: string;

  lostTitle: string;
  lostText: string;
  email: string;
  send: string;
  noEmails: string;
  ifYouRun: string;
  ifYouRunText: string;
  sent: string;
  /** Around the address. */
  sentTo: [string, string];
  sentOnce: string;
  sentOut: string;
  again: string;
  another: string;
  nothing: (write: string) => string;

  newTitle: string;
  newText: (name: string, email: string) => string;
  newOut: string;
  newUntil: (when: string) => string;
  newButton: string;

  asks: (who: string) => string;
  asked: string;
  toProject: (project: string, of: string, host: string) => [string, string, string];
  toCustomer: (customer: string, host: string) => [string, string, string];
  toStaff: (role: string, host: string) => [string, string, string];
  may: string;
  mays: Record<May, string>;
  /** Read out in front of what they can do there, and of what not. */
  yes: string;
  no: string;
  name: string;
  nameHint: (who: string, email: string) => string;
  comeIn: string;
  accept: string;
  otherAccount: (now: string, email: string) => string;
  exists: string;
  noLink: string;
  badLink: string;
}

/** What an invitation lets somebody do, or not. */
export type May =
  | "look"
  | "sites"
  | "mail"
  | "people"
  | "bills"
  | "tickets"
  | "customers"
  | "selling"
  | "servers"
  | "staff";

/** A sentence has the host in it only if they have said who they are. */
const at = (host: string, before: string) => (host ? `${before}${host}` : "");

export const wayInWords: Record<FrontLanguage, WayInWords> = {
  en: {
    hello: "Good to see you",
    behind: (host) => `Your sites, your mail and your bills${at(host, " at ")}.`,
    signIn: "Sign in with your passkey",
    lost: "I lost my passkeys",
    unsupported:
      "This browser cannot use passkeys here. Use a current browser, and open the page at its own address, which begins with https.",
    noAdmin:
      "This installation has no administrator yet. Open the setup link from the server's log.",
    toSetup: "How to get one",
    what: "What is a passkey?",
    whatText:
      "What unlocks this device: your fingerprint, your face or its PIN. It works only here, so nobody can steal it with a false page, and there is no password to forget.",
    notYet: "Not a customer yet?",
    offer: "See what we offer",
    moment: "One moment…",

    lostTitle: "Lost your passkeys?",
    lostText: "Enter the address of your account. You get a link, and make a new passkey with it.",
    email: "Email address",
    send: "Send me a link",
    noEmails: "No emails are sent from here. Ask whoever runs the server for a link.",
    ifYouRun: "If you run the server",
    ifYouRunText: "Owners and other staff get a link from the server itself, as root:",
    sent: "Look into your mail",
    sentTo: ["If ", " has an account here, a link is on its way."],
    sentOnce: "It works once, for 30 minutes. With it, you make a new passkey on this device.",
    sentOut: "All other devices are signed out then, in case somebody has one of yours.",
    again: "Send it again",
    another: "Another address",
    nothing: (write) =>
      write
        ? `Nothing there? Look among the unwanted emails, or write to ${write}.`
        : "Nothing there? Look among the unwanted emails, or ask whoever invited you.",

    newTitle: "Make a new passkey",
    newText: (name, email) => `For ${name}, ${email}.`,
    newOut: "All other devices are signed out then, in case somebody has one of yours.",
    newUntil: (when) => `This link works once, until ${when}.`,
    newButton: "Make a new passkey",

    asks: (who) => `${who} asks you in`,
    asked: "You are asked in",
    toProject: (project, of, host) => [
      "To help with the project ",
      project,
      `${at(of, " of ")}${at(host, ", at ")}.`,
    ],
    toCustomer: (customer, host) => ["To the projects of ", customer, `${at(host, ", at ")}.`],
    toStaff: (role, host) => [`To the staff${at(host, " of ")}, as `, role, "."],
    may: "What you can do there",
    mays: {
      look: "See the sites, and how they do",
      sites: "Change the sites, their files and their databases",
      mail: "Make and remove mailboxes",
      people: "Let others in",
      bills: "See and pay the bills",
      tickets: "Answer customers",
      customers: "Look after customers and their projects",
      selling: "See what is sold, and change it",
      servers: "Look after the servers, and change the settings",
      staff: "Let others into the staff",
    },
    yes: "You can: ",
    no: "You cannot: ",
    name: "Your name",
    nameHint: (who, email) =>
      `So that ${who || "the others there"} ${who ? "knows" : "know"} who it is. Your address is ${email}.`,
    comeIn: "Make a passkey, and come in",
    accept: "Accept, and come in",
    otherAccount: (now, email) =>
      `You are signed in as ${now}. This is for ${email}: sign in with the passkey of that account.`,
    exists: "You have an account here already. Sign in with its passkey, and come in.",
    noLink: "This page needs the link from your invitation. Open the link that you were sent.",
    badLink: "Ask whoever invited you for a new one. If you ordered something, write to your host.",
  },
  de: {
    hello: "Schön, Sie zu sehen",
    behind: (host) => `Ihre Websites, Ihre E-Mails und Ihre Rechnungen${at(host, " bei ")}.`,
    signIn: "Mit Ihrem Passkey anmelden",
    lost: "Ich habe meine Passkeys verloren",
    unsupported:
      "Dieser Browser kann hier keine Passkeys verwenden. Nehmen Sie einen aktuellen Browser, und öffnen Sie die Seite unter ihrer eigenen Adresse, die mit https beginnt.",
    noAdmin:
      "Diese Installation hat noch niemanden, der sie verwaltet. Öffnen Sie den Link zur Einrichtung aus dem Log des Servers.",
    toSetup: "So bekommen Sie einen",
    what: "Was ist ein Passkey?",
    whatText:
      "Das, womit Sie dieses Gerät entsperren: Ihr Finger, Ihr Gesicht oder die PIN. Er gilt nur hier, deshalb kann ihn niemand mit einer falschen Seite stehlen. Ein Passwort, das man vergessen könnte, gibt es nicht.",
    notYet: "Noch kein Kunde?",
    offer: "Sehen Sie, was wir anbieten",
    moment: "Einen Moment…",

    lostTitle: "Passkeys verloren?",
    lostText:
      "Geben Sie die Adresse Ihres Zugangs ein. Sie bekommen einen Link, mit dem Sie einen neuen Passkey erstellen.",
    email: "E-Mail-Adresse",
    send: "Link zusenden",
    noEmails:
      "Von hier werden keine E-Mails gesendet. Fragen Sie nach einem Link, wer sich um den Server kümmert.",
    ifYouRun: "Falls Sie sich um den Server kümmern",
    ifYouRunText: "Inhaber und Mitarbeiter bekommen einen Link vom Server selbst, als root:",
    sent: "Sehen Sie in Ihre E-Mails",
    sentTo: ["Wenn es zu ", " hier einen Zugang gibt, ist ein Link unterwegs."],
    sentOnce:
      "Er gilt einmal, 30 Minuten lang. Sie erstellen damit einen neuen Passkey auf diesem Gerät.",
    sentOut: "Alle anderen Geräte werden dann abgemeldet, falls jemand eines von Ihnen hat.",
    again: "Noch einmal senden",
    another: "Andere Adresse",
    nothing: (write) =>
      write
        ? `Nichts da? Sehen Sie bei den unerwünschten E-Mails nach, oder schreiben Sie an ${write}.`
        : "Nichts da? Sehen Sie bei den unerwünschten E-Mails nach, oder fragen Sie, wer Sie eingeladen hat.",

    newTitle: "Neuen Passkey erstellen",
    newText: (name, email) => `Für ${name}, ${email}.`,
    newOut: "Alle anderen Geräte werden dann abgemeldet, falls jemand eines von Ihnen hat.",
    newUntil: (when) => `Dieser Link gilt einmal, bis ${when}.`,
    newButton: "Neuen Passkey erstellen",

    asks: (who) => `${who} lädt Sie ein`,
    asked: "Sie sind eingeladen",
    toProject: (project, of, host) => [
      "Zur Mitarbeit am Projekt ",
      project,
      `${at(of, " von ")}${at(host, ", bei ")}.`,
    ],
    toCustomer: (customer, host) => ["Zu den Projekten von ", customer, `${at(host, ", bei ")}.`],
    toStaff: (role, host) => [`Ins Team${at(host, " von ")}, als `, role, "."],
    may: "Was Sie dort können",
    mays: {
      look: "Die Websites ansehen, und wie es ihnen geht",
      sites: "Die Websites, ihre Dateien und Datenbanken ändern",
      mail: "Postfächer einrichten und entfernen",
      people: "Andere einladen",
      bills: "Die Rechnungen sehen und bezahlen",
      tickets: "Kunden antworten",
      customers: "Sich um Kunden und ihre Projekte kümmern",
      selling: "Sehen und ändern, was verkauft wird",
      servers: "Sich um die Server kümmern und Einstellungen ändern",
      staff: "Andere ins Team einladen",
    },
    yes: "Sie können: ",
    no: "Sie können nicht: ",
    name: "Ihr Name",
    nameHint: (who, email) =>
      `Damit ${who || "die anderen dort"} ${who ? "weiß" : "wissen"}, wer es ist. Ihre Adresse ist ${email}.`,
    comeIn: "Passkey erstellen und hereinkommen",
    accept: "Annehmen und hereinkommen",
    otherAccount: (now, email) =>
      `Sie sind als ${now} angemeldet. Die Einladung ist für ${email}: Melden Sie sich mit dem Passkey dieses Zugangs an.`,
    exists:
      "Sie haben hier schon einen Zugang. Melden Sie sich mit seinem Passkey an, und kommen Sie herein.",
    noLink:
      "Diese Seite braucht den Link aus Ihrer Einladung. Öffnen Sie den Link, den Sie bekommen haben.",
    badLink:
      "Bitten Sie um einen neuen, wer Sie eingeladen hat. Falls Sie etwas bestellt haben, schreiben Sie Ihrem Anbieter.",
  },
};

/**
 * What an invitation lets somebody do and what not, by the permissions that it gives: what most people ask
 * themselves, and not all of it.
 */
export function maysOf(permissions: readonly string[], staff: boolean, guest: boolean) {
  const has = (...any: string[]) => any.some((p) => permissions.includes(p));
  const all: [May, boolean][] = staff
    ? [
        ["tickets", has("support.answer")],
        ["customers", has("customers.manage", "projects.manage")],
        ["selling", has("sales.manage")],
        ["servers", has("nodes.manage", "settings.manage")],
        ["staff", has("staff.manage")],
      ]
    : [
        // Whoever can change them sees them, too.
        ...(has("hosting.manage") ? [] : ([["look", has("hosting.read")]] as [May, boolean][])),
        ["sites", has("hosting.manage")],
        ["mail", has("hosting.manage")],
        ...(guest ? [] : ([["people", has("people.manage")]] as [May, boolean][])),
        ["bills", has("billing.read")],
      ];
  return {
    can: all.filter(([, is]) => is).map(([m]) => m),
    cannot: all.filter(([, is]) => !is).map(([m]) => m),
  };
}
