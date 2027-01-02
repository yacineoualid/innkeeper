// SPDX-License-Identifier: AGPL-3.0-only

import type { FrontLanguage } from "./frontWords.ts";

/** The languages of the shop, in which whoever ordered comes in, too. */
export type AccountLanguage = FrontLanguage;

/** What somebody reads who makes an account after an order, or shows that an address is theirs. */
export interface AccountWords {
  title: (host: string) => string;
  intro: string;
  /** Above the form: whose address it is, and the order. */
  forOrder: (email: string, order: string) => string;
  unsupported: string;
  exists: (email: string) => string;
  otherAccount: (now: string, email: string) => string;
  accept: string;
  checking: string;
  confirmTitle: string;
  /** The question, once they are signed in. */
  confirmText: (email: string) => string;
  confirmWhy: string;
  confirmSignIn: string;
  confirm: string;
  confirmed: (email: string) => string;
  toPanel: string;
  noLink: string;
}

export const accountWords: Record<AccountLanguage, AccountWords> = {
  en: {
    title: (host) => (host ? `Your panel at ${host}` : "Your panel"),
    intro: "There you find your site, your bills, and how to end what you have.",
    forOrder: (email, order) => `For the order ${order}, with the address ${email}.`,
    unsupported:
      "This browser cannot create passkeys here. Open the link from our email in a current browser, or on your phone.",
    exists: (email) => `You have an account with ${email} already. Sign in with its passkey.`,
    otherAccount: (now, email) =>
      `You are signed in as ${now}. Sign in with the passkey of ${email}.`,
    accept: "Add the order to my account",
    checking: "One moment…",
    confirmTitle: "Is this address yours?",
    confirmText: (email) => `You are about to show that ${email} is your address.`,
    confirmWhy:
      "It lets you back in if you lose your passkeys. If you have not made an account here, close this page.",
    confirmSignIn: "Sign in with the passkey of your account first.",
    confirm: "Yes, it is mine",
    confirmed: (email) => `Thank you. ${email} is your address now.`,
    toPanel: "Go to your panel",
    noLink: "This page needs the link from the email. Open the link that you were sent.",
  },
  de: {
    title: (host) => (host ? `Ihr Kundenbereich bei ${host}` : "Ihr Kundenbereich"),
    intro: "Dort finden Sie Ihre Website, Ihre Rechnungen und die Kündigung.",
    forOrder: (email, order) => `Für die Bestellung ${order}, mit der Adresse ${email}.`,
    unsupported:
      "Dieser Browser kann hier keine Passkeys erstellen. Öffnen Sie den Link aus unserer E-Mail in einem aktuellen Browser oder auf Ihrem Telefon.",
    exists: (email) =>
      `Mit ${email} haben Sie schon einen Zugang. Melden Sie sich mit seinem Passkey an.`,
    otherAccount: (now, email) =>
      `Sie sind als ${now} angemeldet. Melden Sie sich mit dem Passkey von ${email} an.`,
    accept: "Bestellung zu meinem Zugang hinzufügen",
    checking: "Einen Moment…",
    confirmTitle: "Ist das Ihre Adresse?",
    confirmText: (email) => `Sie zeigen uns jetzt, dass ${email} Ihre Adresse ist.`,
    confirmWhy:
      "Mit ihr kommen Sie wieder hinein, falls Sie Ihre Passkeys verlieren. Wenn Sie hier keinen Zugang eingerichtet haben, schließen Sie diese Seite.",
    confirmSignIn: "Melden Sie sich zuerst mit dem Passkey Ihres Zugangs an.",
    confirm: "Ja, das ist meine",
    confirmed: (email) => `Danke. ${email} ist jetzt Ihre Adresse.`,
    toPanel: "Zum Kundenbereich",
    noLink:
      "Diese Seite braucht den Link aus der E-Mail. Öffnen Sie den Link, den Sie bekommen haben.",
  },
};
