// SPDX-License-Identifier: AGPL-3.0-only

import type { FoundKind } from "@innkeeper/api";
import type { Entry } from "./find.tsx";
import { foundIcons } from "./finds.ts";
import { openedKey as key } from "./forget.ts";

/**
 * What somebody opened lately from "Find or do" (ADR-0080). Only this browser knows it, for this person and for
 * the side on which they were, such as a reseller's. It is gone when they sign out, and after two weeks.
 */

const most = 3;
const days = 14;

type Kept = Pick<Entry, "id" | "label" | "hint" | "to" | "asked" | "into"> & {
  what: FoundKind;
  at: number;
};
interface Memory {
  user: string;
  sides: Record<string, Kept[]>;
}

function read(user: string): Memory {
  try {
    const memory = JSON.parse(localStorage.getItem(key) ?? "") as Memory;
    if (memory.user === user && memory.sides) return memory;
  } catch {
    // There is nothing, or nothing that anybody can read.
  }
  return { user, sides: {} };
}

export function openedLately(user: string, side: string, now = Date.now()): Entry[] {
  return (read(user).sides[side] ?? [])
    .filter((k) => now - k.at < days * 86_400_000)
    .slice(0, most)
    .map(({ what, at: _, ...k }) => ({
      ...k,
      kind: "Go to",
      icon: foundIcons[what] ?? foundIcons[0],
    }));
}

/** Things of the kinds that the server finds are kept, and pages are not: these are in the menu. */
export function keepOpened(user: string, side: string, entry: Entry, now = Date.now()) {
  const what = /^found (\d+) /.exec(entry.id)?.[1];
  if (!what) return;
  const memory = read(user);
  const { id, label, to, asked, into } = entry;
  // What it is, or whose. How it was then is old by now.
  const hint = entry.hint?.split(", ")[0];
  memory.sides[side] = [
    { id, label, hint, to, asked, into, what: Number(what), at: now },
    ...(memory.sides[side] ?? []).filter((k) => k.id !== id),
  ].slice(0, most + 2);
  try {
    localStorage.setItem(key, JSON.stringify(memory));
  } catch {
    // The browser keeps nothing: then it begins anew each time.
  }
}
