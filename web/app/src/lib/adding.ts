// SPDX-License-Identifier: AGPL-3.0-only

import type {
  AskSiteResponse,
  CatalogApp,
  Domain,
  LookAtNameResponse,
  ProjectLimit,
  Site,
  Zone,
} from "@innkeeper/api";
import { InstallationState, LimitKind, SiteKind } from "@innkeeper/api";
import type { Step } from "@innkeeper/ui";
import { suggestUserName } from "./catalogue.ts";
import { sentence } from "./format.ts";
import { serverHasSite, siteNamePattern } from "./sites.ts";

// What a new site needs, and what follows by itself from the two questions that the page asks (ADR-0081).

/** What a site shall be. An app of the catalogue goes by its ID, after "app:". */
export type Wish = "wordpress" | "shop" | "files" | "elsewhere" | "own" | `app:${string}`;

/** The apps of the catalogue that the page has among "Something else". */
export const otherApps = (apps: CatalogApp[]) => apps.filter((a) => !a.wordpress);

export const appOf = (wish: Wish) => (wish.startsWith("app:") ? wish.slice(4) : undefined);

/** Where people shall find it: below a domain that is here, at one that somebody has elsewhere, or nowhere yet. */
export type Place = "own" | "theirs" | "later";

/** Such as example.com or example.co.uk: a domain that somebody can have, and not a name in one. */
const registrable = /^[^.]+\.(?:(?:co|com|org|net|ac|gov|or|ne|gv)\.[a-z]{2}|[^.]+)$/;

/** The domains below which a site can have its place: those whose DNS is here first, and then those of other sites. */
export function basesOf(zones: Pick<Zone, "name">[], sites: { domains: Domain[] }[]): string[] {
  const out = zones.map((z) => z.name);
  const below = (name: string) => out.some((b) => name === b || name.endsWith(`.${b}`));
  for (const site of sites) {
    for (const d of site.domains) {
      const name = d.name.replace(/^www\./, "");
      if (!d.redirectTo && !name.startsWith("*") && registrable.test(name) && !below(name)) {
        out.push(name);
      }
    }
  }
  return out;
}

/** The address that comes of what somebody entered; "" for none yet. */
export function addressFor(place: Place, label: string, base: string, domain: string): string {
  if (place === "later") return "";
  if (place === "theirs") return cleanDomain(domain);
  const l = label.trim().toLowerCase();
  if (!base) return "";
  return l ? `${l}.${base}` : base;
}

/** A domain as people paste it, without what stands around it in an address. */
export function cleanDomain(text: string): string {
  return text
    .trim()
    .toLowerCase()
    .replace(/^[a-z]+:\/\//, "")
    .replace(/[/?#].*$/, "")
    .replace(/\.$/, "");
}

/** Whether www. belongs to it, too: to a domain, and not to a name in one. */
export const wantsWww = (address: string) => registrable.test(address);

/** What an address is about: "events" of events.example.com, and "tulip-fair" of tulip-fair.example. */
function word(address: string): string {
  const first = address.replace(/^www\./, "").split(".")[0] ?? "";
  // An umlaut's other spelling says nothing to people.
  return first.startsWith("xn--") ? "" : first;
}

/** The site's own name, which is also that of its folder: of the address, or else of what it is, and free. */
export function siteNameFor(address: string, wish: Wish, taken: Iterable<string>): string {
  const names = new Set(taken);
  const usual = wish === "shop" ? "shop" : wish === "files" ? "pages" : (appOf(wish) ?? "site");
  let base = word(address)
    .replace(/[^a-z0-9-]+/g, "-")
    .replace(/^-+|-+$/g, "");
  if (!base) base = usual;
  if (!/^[a-z]/.test(base)) base = `site-${base}`;
  if (base.length < 3) base = `${base}-site`;
  base = base.slice(0, 32).replace(/-+$/, "");
  if (!siteNamePattern.test(base)) base = "site";
  let name = base;
  for (let n = 2; names.has(name); n++) {
    name = `${base.slice(0, 32 - String(n).length - 1).replace(/-+$/, "")}-${n}`;
  }
  return name;
}

/** The title of a website, for people: "Tulip Fair" of tulip-fair.example. */
export function titleFor(address: string): string {
  return (
    word(address)
      .split(/[-_]+/)
      .filter(Boolean)
      .map((w) => w.slice(0, 1).toUpperCase() + w.slice(1))
      .join(" ") || "My site"
  );
}

/** Who somebody is in a WordPress: never "admin", which attackers try first. */
export function userFor(me: { email?: string; name?: string } | undefined): string {
  const names = [suggestUserName(me?.email ?? ""), suggestUserName(me?.name ?? "")];
  return names.find((n) => n && n !== "admin" && n !== "administrator") ?? "owner";
}

export interface Says {
  tone: "ok" | "wrong" | "so";
  text: string;
  /** So it cannot be: something has to be entered first. */
  stop?: boolean;
}

/** What would become of an address, in a sentence. site is one that has the domain itself already. */
export function saysOfAddress(
  place: Place,
  label: string,
  base: string,
  look: LookAtNameResponse | undefined,
): Says | undefined {
  if (place === "later") {
    return {
      tone: "so",
      text: "It gets an address from us for now. Search engines leave it out until it has your own.",
    };
  }
  if (!look) return undefined;
  if (look.site) {
    return place === "own" && label.trim() === ""
      ? {
          // Nobody has done anything wrong yet.
          tone: "so",
          text: `${base} itself has your ${look.site} already. Give this one a name.`,
          stop: true,
        }
      : {
          tone: "wrong",
          stop: true,
          text: `${look.domain} is that of your ${look.site}. Take another name.`,
        };
  }
  if (look.problem) return { tone: "wrong", stop: true, text: sentence(look.problem) };
  if (look.toShow) {
    return {
      tone: "so",
      text: `${look.domain} leads here already. So you will have to show that it is yours: we tell you how, once the site is there.`,
    };
  }
  if (look.leadsHere) return { tone: "ok", text: `${look.domain} is free.` };
  if (look.zone) {
    return {
      tone: "so",
      text: `${look.domain} is free. People find it once ${look.zone} leads here.`,
    };
  }
  if (look.addresses.length > 0) {
    return {
      tone: "so",
      text: "It leads to another place today, and does so until you change it. When the site is there, we tell you what to change.",
    };
  }
  return {
    tone: "so",
    text: "It leads nowhere yet. When the site is there, we tell you what to enter where you have it.",
  };
}

/** How many sites a plan has room for, if it counts them, and how many are there. */
export function siteRoom(limits: ProjectLimit[] | undefined) {
  const l = limits?.find((x) => x.kind === LimitKind.SITES);
  if (l?.most === undefined) return undefined;
  const used = Number(l.used ?? 0n);
  return { most: Number(l.most), used, full: used >= Number(l.most) };
}

const numbers = ["no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"];
export const inWords = (n: number) => numbers[n] ?? String(n);

/** "Your plan has room for five sites, and all five are there." */
export function fullText(room: { most: number; used: number }): string {
  if (room.most === 0) return "Your plan has no room for websites.";
  if (room.most === 1) return "Your plan has room for one site, and that is there.";
  if (room.used > room.most) {
    return `Your plan has room for ${inWords(room.most)} sites, and ${inWords(room.used)} are there.`;
  }
  return room.most === 2
    ? "Your plan has room for two sites, and both are there."
    : `Your plan has room for ${inWords(room.most)} sites, and all ${inWords(room.most)} are there.`;
}

/** Whether a name gets its record without anybody: its DNS is here, in use, and has no other one for it. */
export const comesByItself = (d: Pick<Domain, "zone" | "zoneUsed" | "zoneRecords">) =>
  d.zone !== "" && d.zoneUsed && d.zoneRecords;

/** What a site is, in the steps by which it is made. */
export interface Making {
  steps: Step[];
  /** All of it is there, and visitors can come in. */
  up: boolean;
  /** Only somebody can go on with it: its domain has to be led here, or shown to be theirs. */
  waits: boolean;
  /** It is the first of the two. */
  leads: boolean;
  /** It could not be made. */
  failed: boolean;
  /** How bright the door is, from 0 to 1. */
  light: number;
}

/**
 * How far a new site is: what its server says of it, and what came of asking it. app is how far the app in a
 * container is that answers for it. Files of one's own are brought by whoever makes it, so they are no step.
 */
export function makingOf(
  site: Pick<
    Site,
    | "name"
    | "folder"
    | "kind"
    | "state"
    | "installation"
    | "domains"
    | "previewDomain"
    | "locked"
    | "wordpress"
    | "appContainer"
  >,
  asked: AskSiteResponse | undefined,
  app?: { name: string; running: boolean; note?: string },
): Making {
  const primary = site.domains.find((d) => d.primary);
  const address = primary?.name || site.previewDomain;
  const placed = serverHasSite(site);
  const certificate = !!asked?.reached || !!primary?.certificateNotAfter;
  // If its record comes by itself, nobody has to do anything.
  const leads =
    !!primary &&
    !primary.proof &&
    !certificate &&
    placed &&
    !!asked &&
    !asked.leadsHere &&
    !comesByItself(primary);
  const waiting = leads || (!!primary?.proof && placed);
  const led = placed && (certificate || !primary || !!asked?.leadsHere);
  const inside = !site.installation && (!app || app.running);
  const failed = site.installation?.state === InstallationState.FAILED;
  const name =
    site.installation?.appName ?? app?.name ?? (site.wordpress ? "WordPress" : undefined);
  const files = !name && site.kind !== SiteKind.APP;

  const list: (Omit<Step, "state"> & { is: boolean; waits?: boolean })[] = [
    {
      id: "place",
      name: files ? "A place for its files" : "A place of its own",
      is: placed,
      note: site.kind === SiteKind.APP ? undefined : site.folder || `sites/${site.name}`,
    },
  ];
  if (address) {
    list.push({
      id: "address",
      name: "Its address",
      is: led && !waiting,
      waits: waiting,
      note: address,
    });
  }
  if (name) {
    list.push({
      id: "app",
      name,
      is: placed && inside,
      note:
        site.installation?.state === InstallationState.RUNNING
          ? site.installation.message.split("\n")[0]
          : app?.note,
    });
  }
  if (address) {
    list.push({
      id: "certificate",
      name: "A certificate",
      is: certificate,
      note: "so that the address is safe",
    });
    list.push({
      id: "open",
      name: "Open to everybody",
      is: certificate && placed && inside && !site.locked,
      note: leads
        ? "until then, people see what is at the old place"
        : "until then, visitors read that it is being set up",
    });
  }
  // One is at work at a time. What the person has to do keeps nothing else from being done.
  const now = failed ? -1 : list.findIndex((s) => !s.is && !s.waits);
  const done = list.filter((s) => s.is).length;
  const up = done === list.length;
  return {
    steps: list.map(({ is, waits: w, note, ...s }, i) => ({
      ...s,
      state: is
        ? "done"
        : w
          ? "waits"
          : i === now && !(waiting && s.id === "certificate")
            ? "now"
            : "later",
      note: w
        ? "waits for you"
        : is && s.id === "certificate"
          ? undefined
          : is && s.id === "open"
            ? undefined
            : note,
    })),
    up,
    waits: waiting,
    leads,
    failed,
    light: up ? 1 : Math.min(0.7, done * 0.15),
  };
}
