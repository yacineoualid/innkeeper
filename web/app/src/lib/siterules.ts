// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  type SiteAccess,
  SiteAccessKind,
  type SiteAttackSign,
  type SiteHeader,
  SiteHeaderSchema,
  type SiteRedirect,
  SiteRedirectSchema,
} from "@innkeeper/api";

/** Who may come in, as the form offers it. */
export const accessChoices: { kind: SiteAccessKind; label: string; hint: string }[] = [
  {
    kind: SiteAccessKind.PASSWORD,
    label: "Whoever has a password",
    hint: "Browsers ask for a name and a password before the site sees anything.",
  },
  {
    kind: SiteAccessKind.ONLY_FROM,
    label: "Only these addresses",
    hint: "Such as an office's. Most connections at home and phones get another address from time to time.",
  },
  {
    kind: SiteAccessKind.NEVER_FROM,
    label: "All but these addresses",
    hint: "It keeps out who comes from them, and nobody who changes their address.",
  },
  {
    kind: SiteAccessKind.EVERYBODY,
    label: "Everybody",
    hint: "For a path below one that is closed, such as /api/hook, which another service calls.",
  },
];

/** What a rule says, in a sentence. */
export function describeAccess(a: SiteAccess): string {
  const list = (items: string[], most: number) =>
    items.length > most
      ? `${items.slice(0, most).join(", ")} and ${items.length - most} more`
      : items.join(", ");
  switch (a.kind) {
    case SiteAccessKind.PASSWORD:
      return `With a password: ${list(
        a.users.map((u) => u.name),
        5,
      )}`;
    case SiteAccessKind.ONLY_FROM:
      return `Only from ${list(a.networks, 5)}`;
    case SiteAccessKind.NEVER_FROM:
      return `Not from ${list(a.networks, 5)}`;
    default:
      return "Everybody";
  }
}

/** What people type between addresses: lines, commas and spaces. */
export function splitList(text: string): string[] {
  return text.split(/[\s,;]+/).filter((s) => s !== "");
}

/**
 * Reads a list of redirects, one on each line: from, to, and for one that is not for
 * good "302" or "307". Lines of Apache's settings, such as "Redirect 301 /a /b", are
 * read as well.
 */
export function parseRedirects(text: string): { redirects: SiteRedirect[]; problem?: string } {
  const redirects: SiteRedirect[] = [];
  for (const [i, line] of text.split("\n").entries()) {
    const said = line.trim();
    if (said === "" || said.startsWith("#")) continue;
    let forNow = false;
    let words = said.split(/[\s,;]+/).filter((w) => w !== "" && w !== "->" && w !== "→");
    if (/^redirect(permanent|temp)?$/i.test(words[0] ?? "")) {
      // Apache's own is for now unless it says otherwise.
      forNow = !/^redirectpermanent$/i.test(words[0] ?? "");
      words = words.slice(1);
      if (/^(301|308|permanent)$/i.test(words[0] ?? "")) forNow = false;
      if (/^(30\d|permanent|temp)$/i.test(words[0] ?? "")) words = words.slice(1);
    } else if (/^30[1278]$/.test(words[2] ?? "")) {
      forNow = words[2] === "302" || words[2] === "307";
      words = words.slice(0, 2);
    }
    const [from, to, ...more] = words;
    if (!from?.startsWith("/") || !to || more.length > 0) {
      return {
        redirects,
        problem: `Line ${i + 1} needs a path and where it leads, such as "/old /new".`,
      };
    }
    redirects.push(create(SiteRedirectSchema, { from, to, forNow }));
  }
  return { redirects };
}

/** Headers that make a browser more careful, and break few sites. */
const careful: [string, string][] = [
  ["Strict-Transport-Security", "max-age=31536000"],
  ["X-Content-Type-Options", "nosniff"],
  ["X-Frame-Options", "SAMEORIGIN"],
  ["Referrer-Policy", "strict-origin-when-cross-origin"],
];

/** Those of the careful headers that a site does not set yet. */
export function carefulHeaders(have: SiteHeader[]): SiteHeader[] {
  const names = new Set(have.map((h) => h.name.toLowerCase()));
  return careful
    .filter(([name]) => !names.has(name.toLowerCase()))
    .map(([name, value]) => create(SiteHeaderSchema, { name, value }));
}

/** What a rule of the filter looks for, by its number in the OWASP Core Rule Set. */
export function describeRule(rule: number): string {
  switch (Math.floor(rule / 1000)) {
    case 911:
      return "An unusual kind of request";
    case 913:
      return "A program that looks for holes";
    case 920:
      return "A request that no browser makes";
    case 921:
      return "Headers hidden in a request";
    case 930:
      return "A file of the server";
    case 931:
      return "A program from elsewhere";
    case 932:
      return "A command for the server";
    case 933:
      return "PHP code";
    case 934:
      return "Code for the server";
    case 941:
      return "A script for other visitors’ browsers";
    case 942:
      return "A question for the database";
    case 943:
      return "Somebody else’s session";
    case 944:
      return "Code for Java";
    default:
      return "Something unusual";
  }
}

/** Where it was, such as "in the field q". */
export function describeWhere(where: string): string {
  const [part, ...rest] = where.split(" ");
  const name = rest.join(" ");
  switch (part) {
    case "field":
      return `in the field ${name}`;
    case "cookie":
      return `in the cookie ${name}`;
    case "header":
      return name === "User-Agent" ? "in the browser’s name" : `in the header ${name}`;
    case "name":
      return "in the name of a file";
    case "address":
      return "in the address";
    default:
      return "in the request";
  }
}

/** Why a request looked like an attack. Rules that say the same of the same place are one. */
export function describeSigns(signs: SiteAttackSign[]): { text: string; rules: number[] }[] {
  const out = new Map<string, number[]>();
  for (const s of signs) {
    const text = `${describeRule(s.rule)}, ${describeWhere(s.where)}`;
    out.set(text, [...(out.get(text) ?? []), s.rule]);
  }
  return [...out].map(([text, rules]) => ({ text, rules }));
}
