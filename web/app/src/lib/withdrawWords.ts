// SPDX-License-Identifier: AGPL-3.0-only

/**
 * What the page says on which consumers withdraw from a contract without signing in. The words on
 * the link and on the button are those of the law, and must stay as they are: § 356a BGB in
 * German, and article 11a of Directive 2011/83/EU in English.
 */
export interface WithdrawWords {
  title: string;
  intro: (host: string) => string;
  name: string;
  contract: string;
  contractHint: string;
  email: string;
  emailHint: string;
  button: string;
  missing: Record<"name" | "contract" | "email", string>;
  failed: string;
  done: string;
  doneEmailed: (email: string) => string;
  doneNotEmailed: string;
  save: string;
  fileName: string;
  /** Leads to the page for whoever is too late, or a firm. */
  late: string;
  cancel: string;
  none: string;
  loading: string;
}

export const withdrawWords: Record<"en" | "de", WithdrawWords> = {
  en: {
    title: "Withdraw from contract here",
    intro: (host) =>
      `Withdraw from what you ordered from ${host} within the last 14 days. You need no account for it, and no reason.`,
    name: "Your name",
    contract: "The contract",
    contractHint:
      "Best the number of the order. The project, a domain or the product will do, too.",
    email: "Email address for the receipt",
    emailHint: "Best the one with which you ordered.",
    button: "Confirm withdrawal",
    missing: {
      name: "Enter your name.",
      contract: "Say which contract you mean.",
      email: "Enter an email address, such as name@example.com.",
    },
    failed: "That did not work",
    done: "Your withdrawal has arrived",
    doneEmailed: (email) => `A receipt goes to ${email}.`,
    doneNotEmailed: "No email can be sent from here. Save this, please.",
    save: "Save as a file",
    fileName: "withdrawal.txt",
    late: "Did you order more than 14 days ago, or for a firm? Then you can still end the contract:",
    cancel: "Cancel contracts here",
    none: "Nobody can withdraw from a contract here.",
    loading: "Loading…",
  },
  de: {
    title: "Vertrag widerrufen",
    intro: (host) =>
      `Widerrufen Sie, was Sie in den letzten 14 Tagen bei ${host} bestellt haben. Ein Konto brauchen Sie dafür nicht, und auch keinen Grund.`,
    name: "Ihr Name",
    contract: "Der Vertrag",
    contractHint:
      "Am besten die Nummer der Bestellung. Das Projekt, eine Domain oder das Produkt geht auch.",
    email: "E-Mail-Adresse für die Eingangsbestätigung",
    emailHint: "Am besten die, mit der Sie bestellt haben.",
    button: "Widerruf bestätigen",
    missing: {
      name: "Geben Sie Ihren Namen ein.",
      contract: "Sagen Sie, welchen Vertrag Sie meinen.",
      email: "Geben Sie eine E-Mail-Adresse ein, zum Beispiel name@example.com.",
    },
    failed: "Das hat nicht geklappt",
    done: "Ihr Widerruf ist eingegangen",
    doneEmailed: (email) => `Eine Eingangsbestätigung geht an ${email}.`,
    doneNotEmailed: "Von hier kann keine E-Mail gesendet werden. Bitte speichern Sie das.",
    save: "Als Datei speichern",
    fileName: "widerruf.txt",
    late: "Haben Sie vor mehr als 14 Tagen bestellt, oder für eine Firma? Dann können Sie den Vertrag immer noch kündigen:",
    cancel: "Verträge hier kündigen",
    none: "Hier kann niemand einen Vertrag widerrufen.",
    loading: "Lädt…",
  },
};
