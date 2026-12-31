// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import { createConnectQueryKey, useQuery } from "@connectrpc/connect-query";
import { NeedService, NeedUrgency, type OpenNeed } from "@innkeeper/api";
import { useQueryClient } from "@tanstack/react-query";
import { useLocation } from "@tanstack/react-router";
import { useEffect } from "react";
import { onChange } from "./changes.ts";
import { type NavGroup, openEntry } from "./nav.ts";
import { useCurrentUser } from "./session.ts";
import { useSide } from "./side.tsx";

/** Whose list it is: in the console that of the side that is chosen, and in the panel one's own. */
export function useWhoseNeeds(): string {
  const { resellerId } = useSide();
  return useLocation({ select: (l) => l.pathname.startsWith("/console") }) ? resellerId : "";
}

/**
 * What waits for whoever is signed in (ADR-0076): for the host, for the reseller whose side is chosen, or
 * what is their own. The menu, the first page and the list have the same, so it is asked for once.
 */
export function useNeeds() {
  const me = useCurrentUser().data;
  const resellerId = useWhoseNeeds();
  return useQuery(
    NeedService.method.listNeeds,
    { resellerId },
    { enabled: !!me, refetchInterval: 60_000, retry: false },
  );
}

/**
 * Asks for the list anew after each change on the page: what was settled goes at once, and with it the number
 * in the menu. Once for a page, in its frame.
 */
export function useFreshNeeds() {
  const queries = useQueryClient();
  useEffect(
    () =>
      onChange(() => {
        void queries.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: NeedService.method.listNeeds,
            cardinality: "finite",
          }),
        });
      }),
    [queries],
  );
}

/** Those that are on the list, and not put away. */
export const waiting = (needs: OpenNeed[] | undefined): OpenNeed[] =>
  (needs ?? []).filter((n) => !n.awayUntil);

export const urgent = (n: OpenNeed) => n.urgency === NeedUrgency.NOW;

/** A path with what comes after its question mark, as the router wants them. */
export function linkOf(link: string): { to: string; search?: Record<string, string> } {
  const [to = "", query] = link.split("?");
  return query ? { to, search: Object.fromEntries(new URLSearchParams(query)) } : { to };
}

/** The entry of the menu under which something is settled, and the group of that. */
function placeOf(groups: NavGroup[], n: OpenNeed) {
  const { entry } = openEntry(groups, linkOf(n.link).to);
  return { entry, group: groups.find((g) => entry && g.entries.includes(entry))?.label };
}

/** The name of the group of the menu in which something is settled, such as "Money". */
export const groupOf = (groups: NavGroup[], n: OpenNeed) => placeOf(groups, n).group;

/**
 * The menu, with how many things wait at each entry. The numbers are those of the list, and of nothing
 * else: what is not on it lights no lamp.
 */
export function withWaits(groups: NavGroup[], needs: OpenNeed[] | undefined): NavGroup[] {
  const at = new Map<string, number>();
  for (const n of waiting(needs)) {
    const { entry } = placeOf(groups, n);
    if (entry) at.set(entry.to, (at.get(entry.to) ?? 0) + n.count);
  }
  return groups.map((g) => ({
    ...g,
    entries: g.entries.map((e) => (at.has(e.to) ? { ...e, waits: at.get(e.to) } : e)),
  }));
}

const words = "No One Two Three Four Five Six Seven Eight Nine Ten Eleven Twelve".split(" ");

/** How many things wait in a project. */
export const waitingIn = (needs: OpenNeed[] | undefined, projectId: string) =>
  waiting(needs)
    .filter((n) => `${linkOf(n.link).to}/`.startsWith(`/panel/projects/${projectId}/`))
    .reduce((sum, n) => sum + n.count, 0);

/** A number as people write it in a sentence. */
export const inWords = (n: number) => words[n] ?? String(n);

/** How it is, in one sentence, such as "Eight things wait, two of them now." */
export function summary(needs: OpenNeed[]): string {
  const n = needs.length;
  if (n === 0) return "Nothing waits for you.";
  const now = needs.filter(urgent).length;
  const all = `${inWords(n)} ${n === 1 ? "thing waits" : "things wait"}`;
  if (now === 0) return `${all}. None of it is urgent.`;
  if (now === n) return `${all}, and ${n === 1 ? "it is" : "all of it is"} urgent.`;
  return `${all}, ${inWords(now).toLowerCase()} of them now.`;
}

/** What the first page says of those that it does not show. */
export function others(needs: OpenNeed[]): string {
  const now = needs.filter(urgent).length;
  const what = `${inWords(needs.length)} more`;
  if (now === needs.length) return what;
  return `${what}, of which ${now === 0 ? "none" : inWords(now).toLowerCase()} is urgent`.replace(
    /which (?!none|one)(\w+) is/,
    "which $1 are",
  );
}

const dayOf = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate());
/** How many days lie between two moments, as a calendar counts them. */
const daysBetween = (a: Date, b: Date) =>
  Math.round((dayOf(b).getTime() - dayOf(a).getTime()) / 86_400_000);
const clock = (d: Date) => d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
const longDay = (d: Date) => d.toLocaleDateString(undefined, { day: "numeric", month: "long" });
const weekday = (d: Date) => d.toLocaleDateString(undefined, { weekday: "long" });

/** Since when something is so. */
export function sinceWhen(since: Timestamp | undefined, now = new Date()): string | undefined {
  if (!since) return undefined;
  const d = timestampDate(since);
  const days = daysBetween(d, now);
  if (days <= 0) return `Since ${clock(d)}`;
  if (days === 1) return "Since yesterday";
  return days < 7 ? `Since ${weekday(d)}` : `Since ${longDay(d)}`;
}

/** When something happens. */
export function inHowLong(until: Timestamp | undefined, now = new Date()): string | undefined {
  if (!until) return undefined;
  const d = timestampDate(until);
  const days = daysBetween(now, d);
  if (days <= 0) return "Today";
  if (days === 1) return "Tomorrow";
  return days <= 21 ? `In ${days} days` : longDay(d);
}

/** When it is, in a few words: what is to come has a day, and the rest a beginning. */
export function when(n: OpenNeed, now = new Date()): string | undefined {
  if (n.urgency === NeedUrgency.SOON) return inHowLong(n.until, now);
  if (n.until && n.urgency === NeedUrgency.TODAY) {
    const days = daysBetween(now, timestampDate(n.until));
    if (days <= 0) return "Until today";
    return days === 1 ? "Until tomorrow" : `Until ${longDay(timestampDate(n.until))}`;
  }
  return sinceWhen(n.since, now);
}

/** A time at which something can come back. */
export interface Later {
  name: string;
  /** What that is, such as "Thursday, 08:00". */
  detail: string;
  at: Date;
}

/** When something can come back: what is urgent within an hour, and the rest on a morning. */
export function laterTimes(n: OpenNeed, now = new Date()): Later[] {
  if (urgent(n)) {
    const at = new Date(now.getTime() + 3_600_000);
    return [{ name: "In an hour", detail: clock(at), at }];
  }
  const morning = (days: number) =>
    new Date(now.getFullYear(), now.getMonth(), now.getDate() + days, 8);
  const toMonday = (8 - now.getDay()) % 7 || 7;
  const at = (name: string, days: number): Later => {
    const d = morning(days);
    // Tomorrow has the name of its day, and a day that is named has its date.
    return { name, detail: `${days === 1 ? weekday(d) : longDay(d)}, ${clock(d)}`, at: d };
  };
  return [
    at("Tomorrow morning", 1),
    // Neither tomorrow nor in a week by another name.
    ...(toMonday > 1 && toMonday < 7 ? [at("On Monday", toMonday)] : []),
    at("In a week", 7),
  ];
}

/** When something that was put away comes back. */
export function backWhen(away: Timestamp | undefined, now = new Date()): string {
  if (!away) return "";
  const d = timestampDate(away);
  const days = daysBetween(now, d);
  if (days <= 0) return `Back at ${clock(d)}`;
  if (days === 1) return `Back tomorrow at ${clock(d)}`;
  return `Back on ${days < 7 ? weekday(d) : longDay(d)}`;
}

/** What somebody reads first in the morning, or later. */
export function greeting(name: string | undefined, now = new Date()): string {
  const hour = now.getHours();
  const good =
    hour < 5 || hour >= 18 ? "Good evening" : hour < 12 ? "Good morning" : "Good afternoon";
  const first = name?.trim().split(/\s+/)[0];
  return first ? `${good}, ${first}` : good;
}
