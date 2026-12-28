// SPDX-License-Identifier: AGPL-3.0-only

import { DomainFree, DomainQuestion } from "@innkeeper/api";
import type { HolderField } from "./holder.ts";
import type { Language } from "./words.ts";

/** What a domain is called while it is made, step by step. */
export type DomainPart = "dns" | "registry" | "site";

/** What the pages say on which somebody finds and orders a domain. */
export interface DomainWords {
  /** For one that they had, and that ran out. */
  hadBack: {
    title: (name: string) => string;
    intro: string;
    toIt: string;
    comes: (name: string) => string;
    comesText: string;
    lost: (name: string) => string;
    lostText: string;
  };
  title: string;
  intro: string;
  search: string;
  searchHint: string;
  look: string;
  looking: string;
  noName: string;
  changed: (label: string) => string;
  otherEnding: (ending: string) => string;
  found: string;
  sum: (free: number, all: number) => string;
  /** How it is with a name. */
  free: Record<DomainFree, string>;
  aYear: (price: string) => string;
  choose: string;
  more: string;
  otherName: string;
  another: string;

  /** On the page of an order for hosting. */
  yours: string;
  register: string;
  registerHint: string;
  mine: string;
  mineHint: string;
  mineName: string;
  mineMissing: string;
  later: string;
  laterHint: string;
  chooseOne: string;
  goesWith: string;

  /** On the page of the shop that is about domains. */
  own: string;
  ownText: string;
  toFind: string;
  withWhich: (name: string) => string;
  take: (goods: string) => string;
  prices: string;
  pricesText: string;
  ending: string;
  year: string;
  back: string;
  backText: string;
  noBack: string;
  registrar: (names: string) => string;
  agreement: string;
  rights: string;

  leads: string;
  here: (project: string) => string;
  hereHint: string;
  elsewhere: string;
  elsewhereHint: string;
  project: string;
  site: string;
  siteHint: string;
  noSite: string;
  noProject: string;
  /** The host has no name servers. */
  notHere: string;
  servers: string;
  serversHint: string;
  twoServers: string;

  holder: string;
  holderText: string;
  /** The same for somebody who has just said who they are. */
  holderYou: string;
  somebodyElse: string;
  forFirm: string;
  fields: Record<HolderField, string>;
  streetHint: string;
  emailHint: string;
  phoneHint: string;
  badEmail: string;
  badPhone: string;
  questions: Record<DomainQuestion, string>;
  choices: Record<string, string>;
  choice: string;

  making: string;
  steps: Record<DomainPart, string>;
  late: string;
  closeIt: string;
  ready: (name: string) => string;
  readyText: string;
  moves: string;
  lost: (name: string) => string;
  lostText: string;
  proof: (name: string) => string;
  leftOut: (why: string) => string;
}

export const domainWords: Record<Language, DomainWords> = {
  en: {
    hadBack: {
      title: (name) => `Have ${name} back`,
      intro:
        "It ran out. The registry keeps it for you for a while, and gives it back for what stands here.",
      toIt: "Back to the domain",
      comes: (name) => `${name} comes back once this is paid`,
      comesText:
        "That usually takes some minutes then. You can close this page: we write to you once it is there.",
      lost: (name) => `${name} could not be had back`,
      lostText:
        "This order has ended with that, and what you paid for it goes back to you. We wrote you an email.",
    },
    title: "Order a domain",
    intro: "Look for a name. You see which ones are free, and what they cost.",
    search: "The name that you want",
    searchHint: "Such as my-bakery, or my-bakery.com",
    look: "Look for it",
    looking: "Asking the registries…",
    noName: "Nothing of this can be in a name. Use letters from a to z, digits and hyphens.",
    changed: (label) =>
      `Names here have letters from a to z, digits, and hyphens between them. So this is about “${label}”.`,
    otherEnding: (ending) => `.${ending} is not on sale here. These are:`,
    found: "Names that you can look at",
    sum: (free, all) =>
      free === 0 ? `None of these ${all} is free.` : `${free} of ${all} are free.`,
    free: {
      [DomainFree.UNSPECIFIED]: "No answer now",
      [DomainFree.YES]: "Free",
      [DomainFree.NO]: "Taken",
      [DomainFree.PREMIUM]: "Costs more, not sold here",
    },
    aYear: (price) => `${price} a year`,
    choose: "Choose",
    more: "Show more endings",
    otherName: "Choose another name",
    another: "Order another domain",

    yours: "Your domain",
    register: "Register a new one",
    registerHint: "You find a name here. A year of it comes on the same bill.",
    mine: "Use one that I have",
    mineHint: "It stays where it is. You see which records it needs.",
    mineName: "The domain that you have",
    mineMissing: "Enter a domain such as example.com, or choose something else above.",
    later: "Decide that later",
    laterHint: "Your site gets an address of ours for now.",
    chooseOne: "Choose a name, or another of these.",
    goesWith: "It is registered as soon as your payment is here, and leads to your new site.",

    own: "A domain of your own",
    ownText: "Look which names are free. You order one together with your hosting.",
    toFind: "Find a name",
    withWhich: (name) => `${name} is free. With which hosting do you want it?`,
    take: (goods) => `Take it with ${goods}`,
    prices: "What domains cost",
    pricesText: "Each year costs the same, the first one too. It is with the tax.",
    ending: "Ending",
    year: "A year",
    back: "Getting it back",
    backText:
      "If a domain ran out, you can have it back for some weeks. That costs this once, besides the next year.",
    noBack: "Not possible here",
    registrar: (names) => `We register domains with ${names}.`,
    agreement: "Their agreement with holders",
    rights: "Your rights and duties as a holder",

    leads: "Where it leads",
    here: (project) => (project ? `To the project ${project}` : "To a project of mine here"),
    hereHint: "Its DNS is here, and a site of yours gets it, with its certificate.",
    elsewhere: "To another place",
    elsewhereHint: "Its DNS is with somebody else, who told you their name servers.",
    project: "Project",
    site: "Site that visitors see there",
    siteHint: "You can change that at any time.",
    noSite: "None yet",
    noProject:
      "You have no project here to which it could lead. So enter the name servers where its DNS is.",
    notHere:
      "Domains cannot lead to your projects here yet. So enter the name servers where its DNS is.",
    servers: "Name servers",
    serversHint: "At least two, each on a line of its own, such as ns1.example.net",
    twoServers: "Enter at least two name servers.",

    holder: "Whose the domain is",
    holderText:
      "The holder has the rights to the domain. The registry gets all of this, and so does the registrar.",
    holderYou:
      "It is yours, with the address and the email address above. The registry and the registrar get them, and what you enter here.",
    somebodyElse: "It is for somebody else",
    forFirm: "It is for a firm, or an organization",
    fields: {
      firm: "Firm or organization",
      firstName: "First name",
      lastName: "Last name",
      street: "Street and number",
      postcode: "Postcode",
      city: "City",
      region: "State or province",
      country: "Country",
      email: "Email address",
      phone: "Telephone number",
    },
    streetHint: "Some registries refuse an address without the number of the house.",
    emailHint:
      "The registrar may write there, and want an answer. Without one, a domain can stop working.",
    phoneHint: "With the code of the country, such as +44 20 7946 0123",
    badEmail: "This does not look like an email address.",
    badPhone: "Enter it with the code of the country, such as +44 20 7946 0123.",
    questions: {
      [DomainQuestion.UNSPECIFIED]: "",
      [DomainQuestion.US_NEXUS]: "What ties the holder to the United States",
      [DomainQuestion.US_PURPOSE]: "What the domain is for",
      [DomainQuestion.EU_CITIZENSHIP]: "Country of the EU of which the holder is a citizen",
    },
    choices: {
      C11: "They are a citizen",
      C12: "They live there for good",
      C21: "It is a firm or an organization from there",
      P1: "Business",
      P2: "A club, a church, or another non-profit",
      P3: "Somebody’s own use",
      P4: "Education",
      P5: "The government",
    },
    choice: "Choose…",

    making: "Your domain is being registered",
    steps: {
      dns: "Its DNS is made",
      registry: "The registry writes it down as yours",
      site: "It gets its records, and its site",
    },
    late: "This takes longer than usual. Somebody looks at it, and you get an email once it is there.",
    closeIt: "You can close this page. You get an email once it is there.",
    ready: (name) => `${name} is yours`,
    readyText: "It can take some hours until everybody in the world finds it.",
    moves:
      "WordPress moves there by itself, usually within minutes. Until then, it is at the address above.",
    lost: (name) => `${name} could not be registered`,
    lostText:
      "Somebody else was faster, or the registry does not give it out. What you paid for it goes back to you. We wrote you an email.",
    proof: (name) =>
      `Look for an email of the registrar, and confirm your address there. Otherwise ${name} stops working after 15 days.`,
    leftOut: (why) => `The site did not get it: ${why}`,
  },
  de: {
    hadBack: {
      title: (name) => `${name} zurückholen`,
      intro:
        "Sie ist ausgelaufen. Die Vergabestelle hält sie noch eine Weile für Sie bereit und gibt sie für das zurück, was hier steht.",
      toIt: "Zurück zur Domain",
      comes: (name) => `${name} kommt zurück, sobald das bezahlt ist`,
      comesText:
        "Das dauert dann meist einige Minuten. Sie können diese Seite schließen: Wir schreiben Ihnen, sobald sie da ist.",
      lost: (name) => `${name} konnte nicht zurückgeholt werden`,
      lostText:
        "Diese Bestellung ist damit beendet, und was Sie dafür bezahlt haben, geht an Sie zurück. Wir haben Ihnen eine E-Mail geschrieben.",
    },
    title: "Eine Domain bestellen",
    intro: "Suchen Sie einen Namen. Sie sehen, welche frei sind und was sie kosten.",
    search: "Der Name, den Sie möchten",
    searchHint: "Zum Beispiel meine-baeckerei oder meine-baeckerei.de",
    look: "Suchen",
    looking: "Wir fragen die Vergabestellen…",
    noName:
      "Daraus lässt sich kein Name machen. Möglich sind Buchstaben von a bis z, Ziffern und Bindestriche.",
    changed: (label) =>
      `Namen bestehen hier aus Buchstaben von a bis z, Ziffern und Bindestrichen dazwischen. Darum geht es hier um „${label}“.`,
    otherEnding: (ending) => `.${ending} gibt es hier nicht. Diese gibt es:`,
    found: "Namen zur Auswahl",
    sum: (free, all) =>
      free === 0
        ? `Von diesen ${all} ist keiner frei.`
        : `${free} von ${all} ${free === 1 ? "ist" : "sind"} frei.`,
    free: {
      [DomainFree.UNSPECIFIED]: "Gerade keine Antwort",
      [DomainFree.YES]: "Frei",
      [DomainFree.NO]: "Vergeben",
      [DomainFree.PREMIUM]: "Kostet mehr, gibt es hier nicht",
    },
    aYear: (price) => `${price} im Jahr`,
    choose: "Auswählen",
    more: "Weitere Endungen zeigen",
    otherName: "Anderen Namen wählen",
    another: "Noch eine Domain bestellen",

    yours: "Ihre Domain",
    register: "Eine neue registrieren",
    registerHint: "Den Namen finden Sie hier. Ein Jahr davon kommt auf dieselbe Rechnung.",
    mine: "Eine verwenden, die ich habe",
    mineHint: "Sie bleibt, wo sie ist. Sie sehen, welche Einträge sie braucht.",
    mineName: "Die Domain, die Sie haben",
    mineMissing: "Geben Sie eine Domain wie example.com ein, oder wählen Sie oben etwas anderes.",
    later: "Das später entscheiden",
    laterHint: "Ihre Website bekommt vorerst eine Adresse von uns.",
    chooseOne: "Wählen Sie einen Namen, oder etwas anderes davon.",
    goesWith: "Sie wird registriert, sobald Ihre Zahlung da ist, und führt zu Ihrer neuen Website.",

    own: "Ihre eigene Domain",
    ownText:
      "Sehen Sie nach, welche Namen frei sind. Sie bestellen einen zusammen mit Ihrem Hosting.",
    toFind: "Einen Namen finden",
    withWhich: (name) => `${name} ist frei. Mit welchem Hosting möchten Sie die Domain?`,
    take: (goods) => `Mit ${goods} nehmen`,
    prices: "Was Domains kosten",
    pricesText: "Jedes Jahr kostet gleich viel, auch das erste. Die Steuer ist enthalten.",
    ending: "Endung",
    year: "Ein Jahr",
    back: "Zurückholen",
    backText:
      "Eine abgelaufene Domain können Sie noch einige Wochen lang zurückholen. Das kostet einmal so viel, zusätzlich zum nächsten Jahr.",
    noBack: "Hier nicht möglich",
    registrar: (names) => `Wir registrieren Domains bei ${names}.`,
    agreement: "Deren Vertrag mit Inhabern",
    rights: "Ihre Rechte und Pflichten als Inhaber",

    leads: "Wohin sie führt",
    here: (project) => (project ? `Zum Projekt ${project}` : "Zu einem Projekt von mir hier"),
    hereHint: "Ihr DNS ist hier, und eine Ihrer Websites bekommt sie, mit Zertifikat.",
    elsewhere: "Woandershin",
    elsewhereHint: "Ihr DNS ist bei jemand anderem, der Ihnen seine Nameserver genannt hat.",
    project: "Projekt",
    site: "Website, die Besucher dort sehen",
    siteHint: "Das können Sie jederzeit ändern.",
    noSite: "Noch keine",
    noProject:
      "Sie haben hier kein Projekt, zu dem sie führen könnte. Geben Sie deshalb die Nameserver ein, bei denen ihr DNS ist.",
    notHere:
      "Domains können noch nicht zu Ihren Projekten hier führen. Geben Sie deshalb die Nameserver ein, bei denen ihr DNS ist.",
    servers: "Nameserver",
    serversHint: "Mindestens zwei, jeder in einer eigenen Zeile, zum Beispiel ns1.example.net",
    twoServers: "Geben Sie mindestens zwei Nameserver ein.",

    holder: "Wem die Domain gehört",
    holderText:
      "Der Inhaber hat die Rechte an der Domain. Die Vergabestelle und der Registrar bekommen alle diese Angaben.",
    holderYou:
      "Sie gehört Ihnen, mit der Anschrift und der E-Mail-Adresse von oben. Die Vergabestelle und der Registrar bekommen diese Angaben, und was Sie hier eingeben.",
    somebodyElse: "Sie ist für jemand anderen",
    forFirm: "Sie ist für eine Firma oder Organisation",
    fields: {
      firm: "Firma oder Organisation",
      firstName: "Vorname",
      lastName: "Nachname",
      street: "Straße und Hausnummer",
      postcode: "Postleitzahl",
      city: "Ort",
      region: "Bundesstaat oder Provinz",
      country: "Land",
      email: "E-Mail-Adresse",
      phone: "Telefonnummer",
    },
    streetHint: "Manche Vergabestellen lehnen eine Adresse ohne Hausnummer ab.",
    emailHint:
      "Der Registrar schreibt vielleicht dorthin und möchte eine Antwort. Ohne sie kann eine Domain ausfallen.",
    phoneHint: "Mit der Vorwahl des Landes, zum Beispiel +49 30 1234567",
    badEmail: "Das sieht nicht wie eine E-Mail-Adresse aus.",
    badPhone: "Geben Sie sie mit der Vorwahl des Landes ein, zum Beispiel +49 30 1234567.",
    questions: {
      [DomainQuestion.UNSPECIFIED]: "",
      [DomainQuestion.US_NEXUS]: "Was den Inhaber mit den USA verbindet",
      [DomainQuestion.US_PURPOSE]: "Wofür die Domain ist",
      [DomainQuestion.EU_CITIZENSHIP]: "EU-Land, dessen Staatsangehörigkeit der Inhaber hat",
    },
    choices: {
      C11: "Staatsangehörigkeit der USA",
      C12: "Dauerhafter Wohnsitz in den USA",
      C21: "Firma oder Organisation aus den USA",
      P1: "Geschäftlich",
      P2: "Verein, Kirche oder andere gemeinnützige Organisation",
      P3: "Privat",
      P4: "Bildung",
      P5: "Behörde",
    },
    choice: "Bitte wählen…",

    making: "Ihre Domain wird registriert",
    steps: {
      dns: "Ihr DNS wird angelegt",
      registry: "Die Vergabestelle trägt sie für Sie ein",
      site: "Sie bekommt ihre Einträge und ihre Website",
    },
    late: "Das dauert länger als sonst. Jemand sieht es sich an, und Sie bekommen eine E-Mail, sobald sie da ist.",
    closeIt: "Sie können diese Seite schließen. Sie bekommen eine E-Mail, sobald sie da ist.",
    ready: (name) => `${name} gehört Ihnen`,
    readyText: "Es kann einige Stunden dauern, bis alle auf der Welt sie finden.",
    moves:
      "WordPress zieht von selbst dorthin um, meistens in wenigen Minuten. Bis dahin ist es unter der Adresse von oben.",
    lost: (name) => `${name} konnte nicht registriert werden`,
    lostText:
      "Jemand anderes war schneller, oder die Vergabestelle gibt sie nicht heraus. Was Sie dafür bezahlt haben, bekommen Sie zurück. Wir haben Ihnen eine E-Mail geschrieben.",
    proof: (name) =>
      `Suchen Sie nach einer E-Mail des Registrars, und bestätigen Sie dort Ihre Adresse. Sonst fällt ${name} nach 15 Tagen aus.`,
    leftOut: (why) => `Die Website hat sie nicht bekommen: ${why}`,
  },
};
