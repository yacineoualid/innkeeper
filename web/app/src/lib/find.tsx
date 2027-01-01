// SPDX-License-Identifier: AGPL-3.0-only

import type { FinderGroup } from "@innkeeper/ui";
import type { LucideIcon } from "lucide-react";
import type { Asked } from "./asked.ts";
import type { Adding } from "./windows.ts";

/** What somebody can go to, do or read (ADR-0080). */
export type Kind = "Do" | "Go to" | "Read";

/** Something into which somebody can look further. */
export interface Into {
  kind: "site" | "mailbox" | "customer";
  id: string;
  name: string;
  projectId: string;
}

export interface Entry {
  id: string;
  kind: Kind;
  label: string;
  icon: LucideIcon;
  hint?: string;
  tone?: "danger";
  /** Other words for it. */
  words?: string;
  /** Whose page it is, such as a site's: by that name alone, one finds the site, and not each of its pages. */
  of?: string;
  /** Where it leads: a page here, or with https:// one elsewhere. */
  to?: string;
  asked?: Asked;
  /** The small window that it opens over the page on which one is. */
  add?: Adding;
  /** What it does in place of leading somewhere. It must be nothing that changes anything. */
  run?: () => void;
  into?: Into;
  /** It was found by the server, which has said how well it fits. */
  fit?: number;
  /** That was for other words, and it does not fit these. */
  old?: boolean;
}

const others: [RegExp, string][] = [
  [/ß/g, "ss"],
  [/æ/g, "ae"],
  [/œ/g, "oe"],
  [/ø/g, "o"],
  [/ł/g, "l"],
  [/đ/g, "d"],
  [/ı/g, "i"],
];

/** Small letters without accents, as the server makes them too (search_plain). */
export function plain(text: string): string {
  const small = text.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();
  return others.reduce((t, [from, to]) => t.replace(from, to), small);
}

// What people write around the words that matter: "how do I add a mailbox".
const small = new Set("a an the to my me i how do can of for with and in on is".split(" "));

/** The words that count of what somebody typed. */
export function wordsOf(typed: string): string[] {
  const all = plain(typed)
    .split(/[\s?!,;:“”"„]+/)
    .filter(Boolean);
  const some = all.filter((w) => !small.has(w));
  return some.length > 0 ? some : all;
}

const literal = (w: string) => w.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
const begins = (text: string, word: string) =>
  new RegExp(`(^|[^\\p{L}\\p{N}])${literal(word)}`, "u").test(text);

/**
 * How well something fits: 0 if the words are its name, or whole words of it, 1 if its words begin so, 2 if
 * other words for it do, 3 if they are somewhere in it. Undefined if it does not.
 */
export function fitOf(words: string[], label: string, other = ""): number | undefined {
  const name = plain(label);
  const more = plain(other);
  if (!words.every((w) => name.includes(w) || more.includes(w))) return undefined;
  if (` ${name} `.includes(` ${words.join(" ")} `)) return 0;
  if (words.every((w) => begins(name, w))) return 1;
  if (words.every((w) => begins(name, w) || begins(more, w))) return 2;
  return 3;
}

/** Where the typed words stand in a name, to mark them. */
export function marksOf(words: string[], label: string): [number, number][] {
  // Letters with accents are one letter here and may be more in the plain text: each is compared by itself.
  const letters = [...label].map(plain);
  const text = letters.join("");
  // The place in the label of each letter of the plain text.
  const at: number[] = [];
  let place = 0;
  for (const [n, letter] of [...label].entries()) {
    for (const _ of letters[n] ?? "") at.push(place);
    place += letter.length;
  }
  at.push(label.length);
  const found = words
    .map((w) => {
      const start = begins(text, w)
        ? text.search(new RegExp(`(?<![\\p{L}\\p{N}])${literal(w)}`, "u"))
        : text.indexOf(w);
      return start < 0 ? undefined : ([start, start + w.length] as const);
    })
    .filter((m) => m !== undefined)
    .sort((a, b) => a[0] - b[0]);
  const out: [number, number][] = [];
  for (const [from, to] of found) {
    const last = out.at(-1);
    const [a, b] = [at[from] ?? 0, at[to] ?? label.length];
    if (last && a <= last[1]) last[1] = Math.max(last[1], b);
    else out.push([a, b]);
  }
  return out;
}

/** How many of each kind are shown. */
const most: Record<Kind, number> = { Do: 5, "Go to": 8, Read: 3 };
/** How many pages stand above what the server found. */
const mostPages = 3;

type Found = Entry & { fit: number };

/**
 * What fits, in groups: first the one with the best of them. What the browser knows itself is there at once.
 * What the server finds comes below it, so that nothing moves away from under somebody's finger. Words in the
 * middle of others, such as "ail" in "mail", count only if nothing better fits here.
 */
export function sortFound(words: string[], known: Entry[], found: Entry[]): [Kind, Entry[]][] {
  const here = known
    .map((e): Found | undefined => {
      if (e.of && fitOf(words, e.of) !== undefined) return undefined;
      const fit = fitOf(words, e.label, e.words);
      return fit === undefined ? undefined : { ...e, fit };
    })
    .filter((e) => e !== undefined)
    .sort((a, b) => a.fit - b.fit);
  const good = here.filter((e) => e.fit < 3);
  const there = found.map((e) => ({ ...e, fit: e.fit ?? 3 }));
  const left = good.length > 0 || there.some((e) => e.fit < 3) ? good : here;
  // Reading about it comes after doing it.
  const lead = (left.find((e) => e.kind !== "Read") ?? there[0])?.kind;
  const kinds: Kind[] = ["Do", "Go to", "Read"];
  const order = lead ? [lead, ...kinds.filter((k) => k !== lead)] : kinds;
  return order
    .map((kind): [Kind, Entry[]] => {
      const pages = left.filter((e) => e.kind === kind);
      const things = there.filter((e) => e.kind === kind);
      const some = things.length > 0 && kind === "Go to" ? pages.slice(0, mostPages) : pages;
      return [kind, [...some, ...things].slice(0, most[kind])];
    })
    .filter(([, list]) => list.length > 0);
}

/** Entries as the finder shows them. */
export function shown(groups: [string, Entry[]][], words: string[]): FinderGroup[] {
  return groups.map(([label, entries]) => ({
    label,
    items: entries.map((e) => ({
      id: e.id,
      label: e.label,
      icon: <e.icon />,
      hint: e.hint,
      tone: e.tone,
      href: e.to,
      marks: marksOf(words, e.label),
      into: e.into && `What you can do with ${e.into.name}`,
      old: e.old,
    })),
  }));
}
