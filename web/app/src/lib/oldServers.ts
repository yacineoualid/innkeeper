// SPDX-License-Identifier: AGPL-3.0-only

import {
  type Move,
  MoveState,
  type OldAccount,
  type OldPackage,
  type OldServer,
  OldServerTrouble,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { worseHere } from "./comparisons.ts";
import { isSwitching, switchGoesOn, switchTrouble, switchWaits, wasLive } from "./switches.ts";

/** What there is to say of an old server first. */
export function describeOldServer(s: OldServer): { label: string; tone: Tone } {
  switch (s.trouble) {
    case OldServerTrouble.AWAY:
      return { label: "Does not answer", tone: "danger" };
    case OldServerTrouble.OTHER:
      return { label: "Has another key", tone: "danger" };
    case OldServerTrouble.NOT_LET_IN:
      return { label: "Does not let us in", tone: "danger" };
    case OldServerTrouble.NO_PANEL:
      return { label: "Has no cPanel", tone: "danger" };
    case OldServerTrouble.NO_ROOM:
      return { label: "No room here", tone: "warning" };
    case OldServerTrouble.ELSE:
      return { label: "Something is wrong", tone: "danger" };
  }
  if (!s.confirmedAt) return { label: "To be compared", tone: "warning" };
  if (s.looking) return { label: "Being looked at", tone: "info" };
  if (under(s) > 0) return { label: "Accounts are coming", tone: "info" };
  if (s.paused) return { label: "Paused", tone: "warning" };
  return { label: "Connected", tone: "success" };
}

const inState = (s: OldServer, ...states: MoveState[]) =>
  s.counts.filter((c) => states.includes(c.state)).reduce((n, c) => n + c.accounts, 0);

/** How many accounts wait or are on their way. */
export const under = (s: OldServer) =>
  inState(s, MoveState.WAITING, MoveState.LOOKING, MoveState.MOVING);

/** Such as "12 accounts, 3 of them live". */
export function countWords(s: OldServer): string {
  const here = inState(s, MoveState.MOVED);
  const live = inState(s, MoveState.LIVE);
  return [
    `${s.accounts} ${s.accounts === 1 ? "account" : "accounts"}`,
    here > 0 ? `${here} here` : "",
    live > 0 ? `${live} live` : "",
  ]
    .filter(Boolean)
    .join(", ");
}

/** Whether something is done for one of the accounts' switches. */
export const switches = (accounts: readonly OldAccount[] | undefined) =>
  accounts?.some((a) => switchGoesOn(a.move?.switch)) ?? false;

/** Whether the page has to be read again soon. */
export const oldServerGoesOn = (s: OldServer | undefined) =>
  s !== undefined && (s.looking || (under(s) > 0 && !s.paused));

/** What the accounts are filtered by. */
export type Shown = "all" | Where | "worse" | "switching" | "trouble";
export type Where = "there" | "coming" | "decide" | "here" | "live";

/** Where an account is, by its move. */
export function shownAs(a: OldAccount): Where {
  const m = a.move;
  switch (m?.state) {
    case MoveState.LOOKED:
    case MoveState.UNUSABLE:
    case MoveState.FAILED:
      return "decide";
    case MoveState.WAITING:
    case MoveState.LOOKING:
    case MoveState.MOVING:
      return m.again ? "here" : "coming";
    case MoveState.MOVED:
      return "here";
    case MoveState.LIVE:
      return "live";
    default:
      return "there";
  }
}

/** Whether an account is shown when somebody asks for these. */
export function isShown(a: OldAccount, shown: Shown): boolean {
  const s = a.move?.switch;
  switch (shown) {
    case "all":
      return true;
    case "worse":
      return worseHere(a.move);
    case "switching":
      return isSwitching(s) || switchWaits(s);
    case "trouble":
      return switchTrouble(s);
    default:
      return shownAs(a) === shown;
  }
}

/** Whether an account can be put into the queue. */
export const canCome = (a: OldAccount) =>
  a.move === undefined ||
  (!a.move.projectId && (a.move.state === MoveState.LOOKED || a.move.state === MoveState.UNUSABLE));

/** Whether what has changed can be fetched for it, without anything being asked first. */
export const canFetch = (a: OldAccount) =>
  a.move?.state === MoveState.MOVED && !isSwitching(a.move.switch) && !wasLive(a.move);

export type Sorting = "name" | "size" | "domain";

/** The accounts that are looked for, in the order that is wanted. */
export function find(
  accounts: readonly OldAccount[],
  words: string,
  shown: Shown,
  by: Sorting,
): OldAccount[] {
  const wanted = words.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const text = (a: OldAccount) =>
    [a.user, a.domain, ...a.domains, a.package, a.owner].join(" ").toLowerCase();
  const out = accounts.filter((a) => isShown(a, shown) && wanted.every((w) => text(a).includes(w)));
  if (by === "size") return out.sort((a, b) => Number(b.bytes - a.bytes));
  if (by === "domain") return out.sort((a, b) => a.domain.localeCompare(b.domain));
  return out.sort((a, b) => a.user.localeCompare(b.user));
}

/** What a move of the queue is at, in a few words. */
export function shortWords(m: Move): string {
  if (m.state === MoveState.LOOKING) {
    if (m.at === "packing") return "is being packed over there";
    if (m.at === "fetching") return "its databases are being fetched";
    return "is being read";
  }
  if (m.state !== MoveState.MOVING) return "";
  if (m.at === "files") return "its files are being fetched";
  if (m.at === "mail") return "its mail is being fetched";
  return "is on its way";
}

const most = (n: bigint, one: string, many: string) =>
  n < 0n ? `any number of ${many}` : `${n.toLocaleString("en-GB")} ${n === 1n ? one : many}`;

/** What a package has, in a line. */
export const packageWords = (p: OldPackage) =>
  [
    p.diskMegabytes < 0n
      ? "no limit for space"
      : p.diskMegabytes >= 1024n
        ? `${(Number(p.diskMegabytes) / 1024).toLocaleString("en-GB", { maximumFractionDigits: 1 })} GB`
        : `${p.diskMegabytes} MB`,
    most(p.addonDomains, "addon domain", "addon domains"),
    most(p.mailboxes, "mailbox", "mailboxes"),
    most(p.databases, "database", "databases"),
  ].join(", ");

/** The resellers of the old server with the accounts that were theirs, the largest first. */
export function formerResellers(accounts: OldAccount[]) {
  const by = new Map<string, OldAccount[]>();
  for (const a of accounts) {
    // An account that owns itself is no reseller for that.
    if (a.owner === "" || a.owner === "root" || a.owner === a.user) continue;
    by.set(a.owner, [...(by.get(a.owner) ?? []), a]);
  }
  return [...by]
    .map(([name, theirs]) => ({ name, accounts: theirs }))
    .sort((a, b) => b.accounts.length - a.accounts.length || a.name.localeCompare(b.name));
}
