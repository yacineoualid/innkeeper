// SPDX-License-Identifier: AGPL-3.0-only

/** What the page for paying says. */
export interface PayWords {
  title: (number: string) => string;
  sum: (sum: string, host: string) => string;
  button: (sum: string) => string;
  loading: string;
  checking: string;
  trial: string;
  trialPaid: string;
  service: (host: string) => string;
  privacy: string;
  paid: string;
  paidText: (number: string, host: string) => string;
  moving: string;
  movingText: (day: string) => string;
  closed: string;
  notPaid: string;
  noFields: string;
  noLink: string;
  noLinkText: string;
  bills: string;
  keepTitle: string;
  keepIntro: (host: string) => string;
  keepButton: string;
  keepTick: string;
  kept: string;
  keptText: (host: string) => string;
  notKept: string;
  asks: (way: string) => string;
  confirm: (sum: string) => string;
  another: string;
}

export const payWords: Record<"en" | "de", PayWords> = {
  en: {
    title: (number) => `Pay bill ${number}`,
    sum: (sum, host) => `${sum} to ${host}`,
    button: (sum) => `Pay ${sum}`,
    loading: "Loading…",
    checking: "Asking whether it was paid…",
    trial: "This is for trying out: no real money moves. Pay with a card for tests.",
    trialPaid: "It was paid, without real money. The bill stays open.",
    service: (host) => `Stripe takes the payment for ${host}, and gets what you enter here.`,
    privacy: "How Stripe handles your data",
    paid: "Thank you",
    paidText: (number, host) => `Bill ${number} of ${host} is paid.`,
    moving: "Your payment is on its way",
    movingText: (day) => `Since ${day}. It can take some days, and you need not do anything.`,
    closed: "This bill cannot be paid here now. It says how to pay it by bank transfer.",
    notPaid: "It was not paid. Try it again, or choose another way to pay.",
    noFields:
      "The fields for paying did not load from Stripe. If you block some sites in your browser, allow js.stripe.com, and open the page again. Or pay by bank transfer, as the bill says.",
    noLink: "There is no such bill",
    noLinkText: "Look whether you copied the whole address from the email.",
    bills: "All your bills",
    keepTitle: "Pay your bills by themselves",
    keepIntro: (host) => `Choose with what the bills of ${host} are paid from now on.`,
    keepButton: "Agree and save",
    keepTick: "Pay the next bills with this, too",
    kept: "That is saved",
    keptText: (host) => `From now on, the bills of ${host} are paid with it.`,
    notKept: "It was not saved. Try it again, or choose another way to pay.",
    asks: (way) => `Your bank wants to see you before it pays with your ${way}.`,
    confirm: (sum) => `Confirm, and pay ${sum}`,
    another: "Or pay in another way:",
  },
  de: {
    title: (number) => `Rechnung ${number} bezahlen`,
    sum: (sum, host) => `${sum} an ${host}`,
    button: (sum) => `${sum} bezahlen`,
    loading: "Wird geladen…",
    checking: "Wir fragen nach, ob bezahlt wurde…",
    trial:
      "Das ist zum Ausprobieren: Es fließt kein echtes Geld. Bezahlen Sie mit einer Testkarte.",
    trialPaid: "Es wurde bezahlt, ohne echtes Geld. Die Rechnung bleibt offen.",
    service: (host) =>
      `Stripe wickelt die Zahlung für ${host} ab und erhält, was Sie hier eingeben.`,
    privacy: "Wie Stripe mit Ihren Daten umgeht",
    paid: "Vielen Dank",
    paidText: (number, host) => `Die Rechnung ${number} von ${host} ist bezahlt.`,
    moving: "Ihre Zahlung ist unterwegs",
    movingText: (day) => `Seit dem ${day}. Das kann einige Tage dauern, und Sie müssen nichts tun.`,
    closed:
      "Diese Rechnung kann hier gerade nicht bezahlt werden. Auf ihr steht, wie Sie das Geld überweisen.",
    notPaid:
      "Es wurde nicht bezahlt. Versuchen Sie es noch einmal, oder wählen Sie eine andere Zahlungsart.",
    noFields:
      "Die Felder zum Bezahlen konnten nicht von Stripe geladen werden. Falls Ihr Browser manche Seiten sperrt, erlauben Sie js.stripe.com und öffnen Sie die Seite noch einmal. Oder überweisen Sie das Geld, wie es auf der Rechnung steht.",
    noLink: "Diese Rechnung gibt es nicht",
    noLinkText: "Sehen Sie nach, ob Sie die ganze Adresse aus der E-Mail kopiert haben.",
    bills: "Alle Ihre Rechnungen",
    keepTitle: "Rechnungen automatisch bezahlen",
    keepIntro: (host) => `Wählen Sie, womit die Rechnungen von ${host} ab jetzt bezahlt werden.`,
    keepButton: "Zustimmen und speichern",
    keepTick: "Auch die nächsten Rechnungen damit bezahlen",
    kept: "Das ist gespeichert",
    keptText: (host) => `Ab jetzt werden die Rechnungen von ${host} damit bezahlt.`,
    notKept:
      "Es wurde nicht gespeichert. Versuchen Sie es noch einmal, oder wählen Sie eine andere Zahlungsart.",
    asks: (way) =>
      `Ihre Bank möchte eine Bestätigung von Ihnen, bevor sie hiermit bezahlt: ${way}.`,
    confirm: (sum) => `Bestätigen und ${sum} bezahlen`,
    another: "Oder bezahlen Sie anders:",
  },
};
