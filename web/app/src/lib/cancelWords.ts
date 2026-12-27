// SPDX-License-Identifier: AGPL-3.0-only

/**
 * What the page says on which people end a contract without signing in. The German words on
 * the link and on the button are those of § 312k BGB, and must stay as they are.
 */
export interface CancelWords {
  title: string;
  intro: (host: string) => string;
  kind: string;
  ordinary: string;
  ordinaryHint: string;
  extraordinary: string;
  extraordinaryHint: string;
  reason: string;
  name: string;
  identity: string;
  identityHint: string;
  contract: string;
  contractHint: string;
  when: string;
  soon: string;
  onDay: string;
  day: string;
  email: string;
  emailHint: string;
  button: string;
  missing: Record<"name" | "contract" | "email" | "reason" | "day", string>;
  failed: string;
  done: string;
  doneEmailed: (email: string) => string;
  doneNotEmailed: string;
  save: string;
  fileName: string;
  none: string;
  loading: string;
}

export const cancelWords: Record<"en" | "de", CancelWords> = {
  en: {
    title: "Cancel contracts here",
    intro: (host) => `End a contract with ${host}. You need no account for it.`,
    kind: "Kind of cancellation",
    ordinary: "Ordinary",
    ordinaryHint: "With the notice that the contract has.",
    extraordinary: "Extraordinary",
    extraordinaryHint: "Without notice, for a good cause.",
    reason: "Reason",
    name: "Your name",
    identity: "Your address or customer number",
    identityHint: "If you like. It helps to find you.",
    contract: "The contract",
    contractHint: "Such as the project, a domain or the product.",
    when: "When it is to end",
    soon: "As soon as possible",
    onDay: "On a day",
    day: "Day",
    email: "Email address for the confirmation",
    emailHint: "Best the one that we know of you.",
    button: "Cancel now",
    missing: {
      name: "Enter your name.",
      contract: "Say which contract you mean.",
      email: "Enter an email address, such as name@example.com.",
      reason: "Say why: without notice, there has to be a good cause.",
      day: "Choose a day.",
    },
    failed: "That did not work",
    done: "Your cancellation has arrived",
    doneEmailed: (email) => `A confirmation goes to ${email}, with the day on which it ends.`,
    doneNotEmailed: "No email can be sent from here. Save this, please.",
    save: "Save as a file",
    fileName: "cancellation.txt",
    none: "No contracts are ended here.",
    loading: "Loading…",
  },
  de: {
    title: "Verträge hier kündigen",
    intro: (host) => `Kündigen Sie einen Vertrag mit ${host}. Ein Konto brauchen Sie dafür nicht.`,
    kind: "Art der Kündigung",
    ordinary: "Ordentliche Kündigung",
    ordinaryHint: "Mit der Frist, die der Vertrag hat.",
    extraordinary: "Außerordentliche Kündigung",
    extraordinaryHint: "Ohne Frist, aus wichtigem Grund.",
    reason: "Kündigungsgrund",
    name: "Ihr Name",
    identity: "Ihre Anschrift oder Kundennummer",
    identityHint: "Freiwillig. Es hilft uns, Sie zu finden.",
    contract: "Der Vertrag",
    contractHint: "Zum Beispiel das Projekt, eine Domain oder das Produkt.",
    when: "Zeitpunkt",
    soon: "Zum frühestmöglichen Zeitpunkt",
    onDay: "Zu einem bestimmten Tag",
    day: "Tag",
    email: "E-Mail-Adresse für die Bestätigung",
    emailHint: "Am besten die, die wir von Ihnen kennen.",
    button: "jetzt kündigen",
    missing: {
      name: "Geben Sie Ihren Namen ein.",
      contract: "Sagen Sie, welchen Vertrag Sie meinen.",
      email: "Geben Sie eine E-Mail-Adresse ein, zum Beispiel name@example.com.",
      reason: "Nennen Sie den Grund: Ohne Frist braucht es einen wichtigen.",
      day: "Wählen Sie einen Tag.",
    },
    failed: "Das hat nicht geklappt",
    done: "Ihre Kündigung ist eingegangen",
    doneEmailed: (email) =>
      `Eine Bestätigung geht an ${email}, mit dem Tag, an dem der Vertrag endet.`,
    doneNotEmailed: "Von hier kann keine E-Mail gesendet werden. Bitte speichern Sie das.",
    save: "Als Datei speichern",
    fileName: "kuendigung.txt",
    none: "Hier werden keine Verträge gekündigt.",
    loading: "Lädt…",
  },
};

export type CancelLanguage = keyof typeof cancelWords;

/** The language of the page: what somebody chose, or the host's. */
export function cancelLanguage(...wanted: (string | undefined)[]): CancelLanguage {
  for (const w of wanted) if (w === "en" || w === "de") return w;
  return "en";
}
