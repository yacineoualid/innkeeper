// SPDX-License-Identifier: AGPL-3.0-only

import { type Limit, LimitKind, OrderState, Period, type Reselling } from "@innkeeper/api";
import type { FrontLanguage } from "../lib/frontWords.ts";
import { describeLimit } from "../lib/plans.ts";

export type Language = FrontLanguage;

/**
 * What the shop says. The words that the law wants next to the button of an order come from the
 * control plane, which keeps them with the order (internal/shop/words.go).
 */
export interface ShopWords {
  title: string;
  closed: string;
  closedText: string;
  none: string;
  noneText: string;
  staffOnly: string;
  nothing: string;
  mailAtFirst: string;
  /** The first page, where there is a site to order. */
  place: string;
  placeText: string;
  often: string;
  /** How often something is paid, as a choice. */
  oftens: Partial<Record<Period, string>>;
  taxIn: string;
  free: string;
  freeText: (from?: string) => string;
  freeField: string;
  look: string;
  withEach: string;
  each: Record<"bring" | "safe" | "wordPress" | "copies", { title: string; text: string }>;
  loading: string;
  once: (fee: string) => string;
  byMonth: (sum: string) => string;
  back: string;
  wrong: string;
  tryAgain: string;
  notFound: string;
  gone: string;

  orderTitle: (what: string) => string;
  /** The first part of an order with a site. */
  site: string;
  period: string;
  begins: string;
  wordPress: string;
  wordPressHint: string;
  empty: string;
  emptyHint: string;
  bring: string;
  bringHint: string;
  domain: string;
  domainHint: string;
  badDomain: string;
  you: string;
  email: string;
  emailHint: string;
  name: string;
  forFirm: string;
  firm: string;
  taxNumber: string;
  taxNumberHint: string;
  numberBad: string;
  numberAsking: string;
  street: string;
  postcode: string;
  city: string;
  region: string;
  regionHint: string;
  country: string;
  voucherAsk: string;
  voucher: string;
  voucherUse: string;
  voucherHolds: (code: string) => string;
  voucherAway: string;
  pay: string;
  online: string;
  onlineHint: string;
  transfer: string;
  transferHint: string;
  noFields: string;
  service: (host: string) => string;
  privacy: string;
  trial: string;
  yourOrder: string;
  sum: string;
  toPay: string;
  tax: string;
  plusTax: string;
  waitForTax: string;
  otherPrice: string;
  readTexts: string;
  missing: string;
  notPaid: string;

  required: (what: string) => string;
  badEmail: string;
  tick: string;

  done: Record<OrderState, { title: string; text: (host: string) => string }>;
  /** For one that waits for somebody of the host's: ending it, and asking about it. */
  review: { cancel: string; sure: string; yes: string; no: string; ask: (email: string) => string };
  checking: string;
  number: (n: string) => string;
  to: string;
  account: string;
  code: string;
  bank: string;
  reference: string;
  amount: string;
  by: string;
  scan: string;
  again: string;

  making: string;
  /** The page says it with a thank-you. */
  thanksMaking: string;
  steps: Record<Step, string>;
  /** What is read out in front of a step. */
  stepSays: Record<"done" | "now" | "waits" | "later", string>;
  closeIt: string;
  late: string;
  ready: string;
  open: string;
  readyText: (wordPress: boolean) => string;
  /** For those who bring the website that they have. */
  toBring: Record<"ready" | "text" | "domain" | "go", string>;
  domainNext: (domain: string) => string;
  domainThen: (wordPress: boolean) => string;
  domainProof: string;
  domainNot: (domain: string) => string;
  /** For customers who order something more, in the panel. */
  more: {
    title: string;
    intro: (host: string) => string;
    what: string;
    paidWith: (way: string) => string;
    payIt: string;
    accepted: string;
    thanks: string;
    paying: string;
    bill: string;
    toBill: string;
    goesOn: string;
    another: string;
  };
  /** The account of whoever ordered. */
  access: Record<
    | "title"
    | "meanwhile"
    | "text"
    | "reseller"
    | "passkey"
    | "open"
    | "later"
    | "enter"
    | "next"
    | "nextText",
    string
  >;
}

/** What is made for somebody, step by step. */
export type Step = "paid" | "project" | "site" | "wordPress" | "answer";

const none = { title: "", text: () => "" };

export const shopWords: Record<Language, ShopWords> = {
  en: {
    title: "What we offer",
    closed: "This shop is closed",
    closedText: "Please come back later.",
    none: "There is no shop here",
    noneText: "If you have an account here, sign in.",
    staffOnly:
      "The shop is closed, and only you see it, because you are signed in and may change sales. What you order here makes a real customer and a real bill.",
    nothing: "There is nothing on sale now.",
    mailAtFirst:
      "For the first 30 days, all mailboxes and programs of a new customer’s project together can write to 100 recipients an hour.",
    place: "A place for your website",
    placeText: "You order on one page, and see all the time what it costs.",
    often: "How often you pay",
    oftens: {
      [Period.MONTH]: "By the month",
      [Period.QUARTER]: "By the quarter",
      [Period.HALF_YEAR]: "By the half-year",
      [Period.YEAR]: "By the year",
      [Period.TWO_YEARS]: "For two years",
      [Period.THREE_YEARS]: "For three years",
    },
    taxIn: "Tax is in it",
    free: "Is your name still free?",
    freeText: (from) =>
      from
        ? `A domain of your own, from ${from} a year. Or bring the one that you have.`
        : "A domain of your own. Or bring the one that you have.",
    freeField: "The name that you want",
    look: "Look",
    withEach: "With each website",
    each: {
      bring: {
        title: "Your old site comes along",
        text: "With its databases and mailboxes",
      },
      safe: { title: "Always encrypted", text: "Each name gets its certificate" },
      wordPress: { title: "WordPress, if you like", text: "Installed, and ready to write in" },
      copies: { title: "A copy each night", text: "You can go back by yourself" },
    },
    loading: "Loading…",
    once: (fee) => `and ${fee} once at the beginning`,
    byMonth: (sum) => `that is ${sum} a month`,
    back: "All that we offer",
    wrong: "Something went wrong",
    tryAgain: "Try again",
    notFound: "There is nothing at this address",
    gone: "This is not on sale any more. Look at what we offer now.",

    orderTitle: (what) => `Order ${what}`,
    site: "Your site",
    period: "How often you pay",
    begins: "How your site begins",
    wordPress: "With WordPress",
    wordPressHint: "Installed and ready to write in.",
    empty: "Empty",
    emptyHint: "For your own files, or another program.",
    bring: "With the website that I have",
    bringHint: "You bring it from your old host, with its databases and mailboxes.",
    domain: "Your domain, if you have one",
    domainHint:
      "Such as example.com. Without one, we give your site an address. You can add yours later.",
    badDomain: "Enter a domain such as example.com, or leave it empty",
    you: "Who you are",
    email: "Email address",
    emailHint: "The confirmation goes there, and the way into your panel.",
    name: "First and last name",
    forFirm: "I order for a firm",
    firm: "Legal name of the firm",
    taxNumber: "VAT number",
    taxNumberHint: "Such as FR12345678901. May be empty.",
    numberBad: "The tax office does not know this number. So the price has our tax in it.",
    numberAsking: "The tax office does not answer now. So the price has our tax in it for now.",
    street: "Street and number",
    postcode: "Postcode",
    city: "City",
    region: "State or province",
    regionHint: "Two letters in the USA, such as TX.",
    country: "Country",
    voucherAsk: "I have a voucher",
    voucher: "Voucher",
    voucherUse: "Use it",
    voucherHolds: (code) => `The voucher ${code} holds.`,
    voucherAway: "Take it away",
    pay: "How you pay",
    online: "Card, direct debit and more",
    onlineHint: "It begins at once.",
    transfer: "Bank transfer",
    transferHint: "It begins once the money is here.",
    noFields:
      "The fields for paying did not load from Stripe. If you block some sites in your browser, allow js.stripe.com, and open the page again.",
    service: (host) => `Stripe takes the payment for ${host}, and gets what you enter here.`,
    privacy: "How Stripe handles your data",
    trial: "This is for trying out: no real money moves. Pay with a card for tests.",
    yourOrder: "Your order",
    sum: "Sum",
    toPay: "To pay now",
    tax: "of which tax",
    plusTax: "plus sales tax",
    waitForTax: "Enter your whole address first: it decides about the tax.",
    otherPrice: "The price was being worked out again. Look at it, and then order.",
    readTexts: "To read:",
    missing: "Something is missing. Look at the fields that are marked.",
    notPaid: "It was not paid. Try it again, or choose another way to pay.",

    required: (what) => `Enter this: ${what}`,
    badEmail: "This is no email address",
    tick: "Tick this to order",

    done: {
      [OrderState.UNSPECIFIED]: none,
      [OrderState.OPEN]: {
        title: "It is not paid yet",
        text: () => "Nothing was ordered so far, and you owe nothing.",
      },
      [OrderState.MOVING]: {
        title: "Your payment is on its way",
        text: (host) =>
          `It can take a week until the money is there. Then ${host} begins, and you get an email. You need not do anything.`,
      },
      [OrderState.WAITING]: {
        title: "Thank you. Now send the money, please",
        text: (host) =>
          `${host} begins once your transfer is here. An email with all of this is on its way to you.`,
      },
      [OrderState.ACCEPTED]: {
        title: "Thank you for your order",
        text: () =>
          "It is accepted. The confirmation, your bill and the way into your panel come by email.",
      },
      [OrderState.LAPSED]: {
        title: "This order is over",
        text: () => "No transfer came. You owe nothing. You can order again at any time.",
      },
      [OrderState.DROPPED]: {
        title: "This order is over",
        text: () => "It was not paid, so nothing was ordered. You can order again at any time.",
      },
      [OrderState.ODD]: {
        title: "We are looking at your payment",
        text: (host) =>
          `Your money is there, but something about it does not fit your order. ${host} looks at it, and writes to you.`,
      },
      [OrderState.REVIEW]: {
        title: "Your order has arrived",
        text: (host) =>
          `Somebody at ${host} looks at it before it is accepted. That usually takes less than a working day, and you get an email then. If it cannot be accepted, you get all of your money back.`,
      },
      [OrderState.REFUSED]: {
        title: "This order is over",
        text: () =>
          "It became no contract. All of your money goes back to where it came from. Banks take up to ten days for that.",
      },
    },
    review: {
      cancel: "Cancel the order",
      sure: "Then nothing is made, and all of your money goes back.",
      yes: "Yes, cancel it",
      no: "Keep it",
      ask: (email) => `If you have a question, write to ${email}.`,
    },
    checking: "Asking whether it was paid…",
    number: (n) => `Order ${n}`,
    to: "To",
    account: "Account",
    code: "BIC or bank code",
    bank: "Bank",
    reference: "Reference",
    amount: "Amount",
    by: "By",
    scan: "Or scan this with your bank's app:",
    again: "Back to the shop",

    making: "Your site is being made",
    thanksMaking: "Thank you. It is being made",
    steps: {
      paid: "Your order is accepted",
      project: "Your place on the server",
      site: "Your site",
      wordPress: "WordPress",
      answer: "The certificate, and a first visit",
    },
    stepSays: { done: "Done: ", now: "Now: ", waits: "Waits for you: ", later: "To come: " },
    closeIt:
      "This takes about a minute. You can close this page: we write to you when it is there.",
    late: "This takes longer than usual. We know about it and look into it. Your order is safe, and we write to you when your site is there.",
    ready: "Your site is there",
    open: "Open your site",
    readyText: (wordPress) =>
      wordPress
        ? "WordPress is in it already. You sign in to it from your panel: the way there is in our email."
        : "It has a page that says that it is new. How to put your own files there is in your panel: the way there is in our email.",
    toBring: {
      ready: "The place for your site is ready",
      text: "Now bring your site here. The page for that is in your panel: the way there is in our email.",
      domain:
        "Leave your domain as it is for now: your old site goes on. Once your site is here, that page says what to change.",
      go: "Bring your site here",
    },
    domainNext: (domain) => `To have it at ${domain}, enter this where the DNS of the domain is:`,
    domainThen: (wordPress) =>
      wordPress
        ? "That takes up to some hours. Then open the site in your panel, and move WordPress to the domain."
        : "That takes up to some hours. Then it answers there, too.",
    domainProof:
      "The first one shows us that the domain is yours: it led to our server already, before you ordered.",
    domainNot: (domain) => `${domain} could not be added to it. We look into that.`,
    more: {
      title: "Order something more",
      intro: (host) => `What ${host} offers. You have it at once.`,
      what: "What you want",
      paidWith: (way) => `The bill is paid by itself with your ${way}, like the others.`,
      payIt: "You get a bill for it, and pay that as before.",
      accepted: "It is accepted. The confirmation and your bill come by email.",
      thanks: "Thank you for your order",
      paying: "The bill is being paid with what you keep for that.",
      bill: "The bill for it is there, too.",
      toBill: "Look at the bill, and pay it",
      goesOn: "See how it goes on",
      another: "Order something else",
    },
    access: {
      title: "Your panel",
      meanwhile: "Meanwhile: your panel",
      next: "What comes next",
      nextText: "Write your first page, and make a mailbox. Both are in your panel.",
      text: "There you find your site, your bills, and how to end what you have.",
      reseller:
        "You are a reseller now. In your panel, you add the first of your own customers under Customers.",
      passkey:
        "You sign in with a passkey: the fingerprint, the face or the PIN with which you unlock this device. There is no password that you could forget.",
      open: "Set up my access",
      later: "You can also do it later, or on another device: the link is in our email.",
      enter: "Go to your panel",
    },
  },
  de: {
    title: "Unser Angebot",
    closed: "Dieser Shop ist geschlossen",
    closedText: "Bitte schauen Sie später wieder vorbei.",
    none: "Hier gibt es keinen Shop",
    noneText: "Wenn Sie hier ein Konto haben, melden Sie sich an.",
    staffOnly:
      "Der Shop ist geschlossen. Nur Sie sehen ihn, weil Sie angemeldet sind und den Verkauf ändern dürfen. Was Sie hier bestellen, ergibt einen echten Kunden und eine echte Rechnung.",
    nothing: "Gerade gibt es hier nichts zu kaufen.",
    mailAtFirst:
      "In den ersten 30 Tagen können alle Postfächer und Programme im Projekt eines neuen Kunden zusammen an 100 Empfänger pro Stunde schreiben.",
    place: "Ein Platz für Ihre Website",
    placeText: "Sie bestellen auf einer Seite und sehen dabei immer, was es kostet.",
    often: "Wie oft Sie bezahlen",
    oftens: {
      [Period.MONTH]: "Pro Monat",
      [Period.QUARTER]: "Pro Quartal",
      [Period.HALF_YEAR]: "Pro Halbjahr",
      [Period.YEAR]: "Pro Jahr",
      [Period.TWO_YEARS]: "Für zwei Jahre",
      [Period.THREE_YEARS]: "Für drei Jahre",
    },
    taxIn: "inklusive MwSt.",
    free: "Ist Ihr Name noch frei?",
    freeText: (from) =>
      from
        ? `Eine eigene Domain, ab ${from} im Jahr. Oder bringen Sie Ihre mit.`
        : "Eine eigene Domain. Oder bringen Sie Ihre mit.",
    freeField: "Der Name, den Sie möchten",
    look: "Suchen",
    withEach: "Bei jeder Website dabei",
    each: {
      bring: {
        title: "Ihre bisherige Website zieht mit um",
        text: "Samt Datenbanken und Postfächern",
      },
      safe: { title: "Immer verschlüsselt", text: "Jeder Name bekommt sein Zertifikat" },
      wordPress: { title: "WordPress, wenn Sie möchten", text: "Eingerichtet, Sie schreiben los" },
      copies: { title: "Jede Nacht eine Kopie", text: "Sie können selbst zurück" },
    },
    loading: "Wird geladen…",
    once: (fee) => `und ${fee} einmalig zu Beginn`,
    byMonth: (sum) => `das sind ${sum} im Monat`,
    back: "Zum ganzen Angebot",
    wrong: "Etwas ist schiefgegangen",
    tryAgain: "Noch einmal versuchen",
    notFound: "Unter dieser Adresse gibt es nichts",
    gone: "Das wird nicht mehr verkauft. Sehen Sie sich an, was es jetzt gibt.",

    orderTitle: (what) => `${what} bestellen`,
    site: "Ihre Website",
    period: "Wie oft Sie bezahlen",
    begins: "Womit Ihre Website beginnt",
    wordPress: "Mit WordPress",
    wordPressHint: "Fertig eingerichtet, Sie können gleich schreiben.",
    empty: "Leer",
    emptyHint: "Für eigene Dateien oder ein anderes Programm.",
    bring: "Mit meiner bisherigen Website",
    bringHint:
      "Sie bringen sie von Ihrem bisherigen Anbieter mit, samt Datenbanken und Postfächern.",
    domain: "Ihre Domain, falls Sie eine haben",
    domainHint:
      "Zum Beispiel example.com. Ohne Domain bekommt Ihre Website eine Adresse von uns. Sie können Ihre auch später eintragen.",
    badDomain: "Geben Sie eine Domain wie example.com ein, oder lassen Sie das Feld leer",
    you: "Wer Sie sind",
    email: "E-Mail-Adresse",
    emailHint: "Dorthin gehen die Bestätigung und der Zugang zu Ihrem Kundenbereich.",
    name: "Vor- und Nachname",
    forFirm: "Ich bestelle für eine Firma",
    firm: "Name der Firma",
    taxNumber: "USt-IdNr.",
    taxNumberHint: "Zum Beispiel DE123456789. Kann leer bleiben.",
    numberBad: "Das Finanzamt kennt diese Nummer nicht. Deshalb ist unsere Steuer im Preis.",
    numberAsking:
      "Das Finanzamt antwortet gerade nicht. Deshalb ist unsere Steuer erst einmal im Preis.",
    street: "Straße und Hausnummer",
    postcode: "Postleitzahl",
    city: "Ort",
    region: "Bundesstaat oder Provinz",
    regionHint: "In den USA zwei Buchstaben, zum Beispiel TX.",
    country: "Land",
    voucherAsk: "Ich habe einen Gutschein",
    voucher: "Gutschein",
    voucherUse: "Einlösen",
    voucherHolds: (code) => `Der Gutschein ${code} gilt.`,
    voucherAway: "Entfernen",
    pay: "Wie Sie bezahlen",
    online: "Karte, Lastschrift und mehr",
    onlineHint: "Es geht sofort los.",
    transfer: "Überweisung",
    transferHint: "Es geht los, sobald das Geld da ist.",
    noFields:
      "Die Felder zum Bezahlen konnten nicht von Stripe geladen werden. Falls Ihr Browser manche Seiten sperrt, erlauben Sie js.stripe.com und öffnen Sie die Seite noch einmal.",
    service: (host) =>
      `Stripe wickelt die Zahlung für ${host} ab und erhält, was Sie hier eingeben.`,
    privacy: "Wie Stripe mit Ihren Daten umgeht",
    trial:
      "Das ist zum Ausprobieren: Es fließt kein echtes Geld. Bezahlen Sie mit einer Testkarte.",
    yourOrder: "Ihre Bestellung",
    sum: "Summe",
    toPay: "Jetzt zu bezahlen",
    tax: "darin Steuer",
    plusTax: "zuzüglich Sales Tax",
    waitForTax: "Geben Sie zuerst Ihre ganze Adresse ein: Davon hängt die Steuer ab.",
    otherPrice:
      "Der Preis wurde gerade neu berechnet. Sehen Sie ihn sich an, und bestellen Sie dann.",
    readTexts: "Zum Lesen:",
    missing: "Es fehlt noch etwas. Sehen Sie sich die markierten Felder an.",
    notPaid:
      "Es wurde nicht bezahlt. Versuchen Sie es noch einmal, oder wählen Sie eine andere Zahlungsart.",

    required: (what) => `Bitte ausfüllen: ${what}`,
    badEmail: "Das ist keine E-Mail-Adresse",
    tick: "Dieses Häkchen ist für die Bestellung nötig",

    done: {
      [OrderState.UNSPECIFIED]: none,
      [OrderState.OPEN]: {
        title: "Es ist noch nicht bezahlt",
        text: () => "Bisher wurde nichts bestellt, und Sie schulden nichts.",
      },
      [OrderState.MOVING]: {
        title: "Ihre Zahlung ist unterwegs",
        text: (host) =>
          `Es kann eine Woche dauern, bis das Geld da ist. Dann legt ${host} los, und Sie bekommen eine E-Mail. Sie müssen nichts tun.`,
      },
      [OrderState.WAITING]: {
        title: "Vielen Dank. Bitte überweisen Sie jetzt",
        text: (host) =>
          `${host} legt los, sobald Ihre Überweisung da ist. Eine E-Mail mit allen Angaben ist unterwegs zu Ihnen.`,
      },
      [OrderState.ACCEPTED]: {
        title: "Vielen Dank für Ihre Bestellung",
        text: () =>
          "Sie ist angenommen. Die Bestätigung, Ihre Rechnung und der Zugang zu Ihrem Kundenbereich kommen per E-Mail.",
      },
      [OrderState.LAPSED]: {
        title: "Diese Bestellung ist erloschen",
        text: () =>
          "Es kam keine Überweisung. Sie schulden nichts und können jederzeit neu bestellen.",
      },
      [OrderState.DROPPED]: {
        title: "Diese Bestellung ist erloschen",
        text: () =>
          "Sie wurde nicht bezahlt, deshalb wurde nichts bestellt. Sie können jederzeit neu bestellen.",
      },
      [OrderState.ODD]: {
        title: "Wir sehen uns Ihre Zahlung an",
        text: (host) =>
          `Ihr Geld ist da, aber etwas daran passt nicht zu Ihrer Bestellung. ${host} kümmert sich darum und schreibt Ihnen.`,
      },
      [OrderState.REVIEW]: {
        title: "Ihre Bestellung ist eingegangen",
        text: (host) =>
          `Bevor sie angenommen wird, sieht sie sich jemand von ${host} an. Das dauert meist weniger als einen Werktag, dann bekommen Sie eine E-Mail. Falls sie nicht angenommen werden kann, bekommen Sie Ihr ganzes Geld zurück.`,
      },
      [OrderState.REFUSED]: {
        title: "Diese Bestellung ist beendet",
        text: () =>
          "Es gibt keinen Vertrag. Ihr ganzes Geld geht dorthin zurück, woher es kam. Banken brauchen dafür bis zu zehn Tage.",
      },
    },
    review: {
      cancel: "Bestellung stornieren",
      sure: "Dann wird nichts eingerichtet, und Ihr ganzes Geld geht zurück.",
      yes: "Ja, stornieren",
      no: "Behalten",
      ask: (email) => `Wenn Sie eine Frage haben, schreiben Sie an ${email}.`,
    },
    checking: "Wir fragen nach, ob bezahlt wurde…",
    number: (n) => `Bestellung ${n}`,
    to: "An",
    account: "Konto",
    code: "BIC oder Bankleitzahl",
    bank: "Bank",
    reference: "Verwendungszweck",
    amount: "Betrag",
    by: "Bis zum",
    scan: "Oder scannen Sie das mit der App Ihrer Bank:",
    again: "Zurück zum Shop",

    making: "Ihre Website wird eingerichtet",
    thanksMaking: "Vielen Dank. Es wird eingerichtet",
    steps: {
      paid: "Ihre Bestellung ist angenommen",
      project: "Ihr Platz auf dem Server",
      site: "Ihre Website",
      wordPress: "WordPress",
      answer: "Das Zertifikat und ein erster Besuch",
    },
    stepSays: {
      done: "Erledigt: ",
      now: "Jetzt: ",
      waits: "Wartet auf Sie: ",
      later: "Kommt noch: ",
    },
    closeIt:
      "Das dauert ungefähr eine Minute. Sie können diese Seite schließen: Wir schreiben Ihnen, wenn sie da ist.",
    late: "Das dauert länger als sonst. Wir wissen davon und kümmern uns darum. Ihre Bestellung ist sicher, und wir schreiben Ihnen, wenn Ihre Website da ist.",
    ready: "Ihre Website ist da",
    open: "Website öffnen",
    readyText: (wordPress) =>
      wordPress
        ? "WordPress ist schon darin. Sie melden sich dort von Ihrem Kundenbereich aus an: Der Weg dorthin steht in unserer E-Mail."
        : "Sie zeigt eine Seite, auf der steht, dass sie neu ist. Wie Sie eigene Dateien hinbringen, steht in Ihrem Kundenbereich: Der Weg dorthin steht in unserer E-Mail.",
    toBring: {
      ready: "Der Platz für Ihre Website ist bereit",
      text: "Bringen Sie Ihre Website jetzt her. Die Seite dafür ist in Ihrem Kundenbereich: Der Weg dorthin steht in unserer E-Mail.",
      domain:
        "Lassen Sie Ihre Domain vorerst, wie sie ist: Ihre bisherige Website läuft weiter. Sobald Ihre Website hier ist, steht auf dieser Seite, was zu ändern ist.",
      go: "Website herbringen",
    },
    domainNext: (domain) =>
      `Damit sie unter ${domain} erreichbar ist, tragen Sie das dort ein, wo die DNS-Einträge der Domain sind:`,
    domainThen: (wordPress) =>
      wordPress
        ? "Das dauert bis zu einigen Stunden. Öffnen Sie dann die Website in Ihrem Kundenbereich, und ziehen Sie WordPress auf die Domain um."
        : "Das dauert bis zu einigen Stunden. Danach ist sie auch dort zu sehen.",
    domainProof:
      "Der erste zeigt uns, dass die Domain Ihnen gehört: Sie führte schon vor Ihrer Bestellung zu unserem Server.",
    domainNot: (domain) => `${domain} konnte nicht eingetragen werden. Wir kümmern uns darum.`,
    more: {
      title: "Mehr bestellen",
      intro: (host) => `Das Angebot von ${host}. Sie haben es sofort.`,
      what: "Was Sie möchten",
      paidWith: (way) => `Die Rechnung wird wie die anderen von selbst bezahlt, über: ${way}.`,
      payIt: "Sie bekommen dafür eine Rechnung und bezahlen sie wie bisher.",
      accepted: "Sie ist angenommen. Die Bestätigung und Ihre Rechnung kommen per E-Mail.",
      thanks: "Vielen Dank für Ihre Bestellung",
      paying: "Die Rechnung wird mit dem bezahlt, was Sie dafür hinterlegt haben.",
      bill: "Die Rechnung dafür ist auch schon da.",
      toBill: "Rechnung ansehen und bezahlen",
      goesOn: "Sehen, wie es weitergeht",
      another: "Noch etwas bestellen",
    },
    access: {
      title: "Ihr Kundenbereich",
      meanwhile: "In der Zwischenzeit: Ihr Kundenbereich",
      next: "Wie es weitergeht",
      nextText:
        "Schreiben Sie Ihre erste Seite, und richten Sie ein Postfach ein. Beides geht im Kundenbereich.",
      text: "Dort finden Sie Ihre Website, Ihre Rechnungen und die Kündigung.",
      reseller:
        "Sie sind jetzt Reseller. In Ihrem Kundenbereich legen Sie unter Customers den ersten eigenen Kunden an.",
      passkey:
        "Sie melden sich mit einem Passkey an: mit dem Finger, dem Gesicht oder der PIN, mit der Sie dieses Gerät entsperren. Ein Passwort, das man vergessen könnte, gibt es nicht.",
      open: "Zugang einrichten",
      later: "Das geht auch später oder auf einem anderen Gerät: Der Link steht in unserer E-Mail.",
      enter: "Zum Kundenbereich",
    },
  },
};

const every: Record<Language, Partial<Record<Period, string>>> = {
  en: {
    [Period.ONCE]: "once",
    [Period.MONTH]: "a month",
    [Period.QUARTER]: "every 3 months",
    [Period.HALF_YEAR]: "every 6 months",
    [Period.YEAR]: "a year",
    [Period.TWO_YEARS]: "every 2 years",
    [Period.THREE_YEARS]: "every 3 years",
  },
  de: {
    [Period.ONCE]: "einmalig",
    [Period.MONTH]: "im Monat",
    [Period.QUARTER]: "alle 3 Monate",
    [Period.HALF_YEAR]: "alle 6 Monate",
    [Period.YEAR]: "im Jahr",
    [Period.TWO_YEARS]: "alle 2 Jahre",
    [Period.THREE_YEARS]: "alle 3 Jahre",
  },
};

/** After an amount: how often it is paid. */
export const perPeriod = (language: Language, period: Period) => every[language][period] ?? "";

/** The period that an address names, such as "year". */
export const periodNames: Record<string, Period> = {
  once: Period.ONCE,
  month: Period.MONTH,
  quarter: Period.QUARTER,
  half_year: Period.HALF_YEAR,
  year: Period.YEAR,
  two_years: Period.TWO_YEARS,
  three_years: Period.THREE_YEARS,
};

// One, several, and any number of something.
const things: Record<Language, [LimitKind, string, string, string][]> = {
  en: [
    [LimitKind.DISK_SPACE, "of space", "of space", "Space without a limit"],
    [LimitKind.SITES, "site", "sites", "Any number of sites"],
    [LimitKind.DATABASES, "database", "databases", "Any number of databases"],
    [LimitKind.MAILBOXES, "mailbox", "mailboxes", "Any number of mailboxes"],
    [LimitKind.MEMORY, "of memory", "of memory", ""],
  ],
  de: [
    [LimitKind.DISK_SPACE, "Speicherplatz", "Speicherplatz", "Speicherplatz ohne Grenze"],
    [LimitKind.SITES, "Website", "Websites", "Beliebig viele Websites"],
    [LimitKind.DATABASES, "Datenbank", "Datenbanken", "Beliebig viele Datenbanken"],
    [LimitKind.MAILBOXES, "Postfach", "Postfächer", "Beliebig viele Postfächer"],
    [LimitKind.MEMORY, "Arbeitsspeicher", "Arbeitsspeicher", ""],
  ],
};

/** Whether a new customer can send less for a while than what the plan says (ADR-0052). */
export function lessMailAtFirst(limits: Limit[]): boolean {
  const of = (kind: LimitKind) => limits.find((l) => l.kind === kind);
  const boxes = of(LimitKind.MAILBOXES);
  return !!boxes && boxes.most !== 0n && (of(LimitKind.MAIL_RECIPIENTS)?.most ?? 101n) > 100n;
}

/** What hosting has, as a buyer wants to know it. What it has none of is left out. */
export function whatIsIn(language: Language, limits: Limit[]): string[] {
  if (limits.length === 0) return [];
  return things[language].flatMap(([kind, one, many, any]) => {
    const most = limits.find((l) => l.kind === kind)?.most;
    if (most === undefined) return any ? [any] : [];
    if (most === 0n) return [];
    return [`${describeLimit({ kind, most })} ${most === 1n ? one : many}`];
  });
}

const reselling = {
  en: {
    customers: (n?: number) =>
      n === undefined
        ? "Any number of customers of your own"
        : `${n} customer${n === 1 ? "" : "s"} of your own`,
    projects: (n?: number) =>
      n === undefined
        ? "Any number of projects for them"
        : `${n} project${n === 1 ? "" : "s"} for them`,
    disk: (size?: string) => (size ? `${size} of space for all together` : "Space without a limit"),
    each: (what: string) => `The largest project: ${what}`,
    name: "Your customers know the panel by your name",
    sells: "A shop of your own, with bills in your name",
  },
  de: {
    customers: (n?: number) =>
      n === undefined
        ? "Beliebig viele eigene Kunden"
        : n === 1
          ? "1 eigener Kunde"
          : `${n} eigene Kunden`,
    projects: (n?: number) =>
      n === undefined
        ? "Beliebig viele Projekte für sie"
        : n === 1
          ? "1 Projekt für sie"
          : `${n} Projekte für sie`,
    disk: (size?: string) =>
      size ? `${size} Speicherplatz für alle zusammen` : "Speicherplatz ohne Grenze",
    each: (what: string) => `Das größte Projekt: ${what}`,
    name: "Ihre Kunden sehen das Panel unter Ihrem Namen",
    sells: "Ein eigener Shop, mit Rechnungen in Ihrem Namen",
  },
};

/** What somebody gets who is a reseller by it (ADR-0068). */
export function whatResellersGet(language: Language, r: Reselling): string[] {
  const w = reselling[language];
  const each = whatIsIn(language, r.largest)
    .slice(0, 3)
    .map((t) => t.replace(/^(Any|Space|Beliebig)/, (first) => first.toLowerCase()))
    .join(", ");
  return [
    w.customers(r.customers),
    w.projects(r.projects),
    w.disk(
      r.diskBytes === undefined
        ? undefined
        : describeLimit({ kind: LimitKind.DISK_SPACE, most: r.diskBytes }),
    ),
    ...(each ? [w.each(each)] : []),
    ...(r.ownBrand ? [w.name] : []),
    ...(r.sells ? [w.sells] : []),
  ];
}
