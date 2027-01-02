// SPDX-License-Identifier: AGPL-3.0-only

import {
  ComparisonWord,
  type Move,
  MoveStand,
  MoveState,
  type OldAccount,
  type OldPackage,
  type OldServer,
  OldServerTrouble,
} from "@innkeeper/api";
import type { Tallied, Tone } from "@innkeeper/ui";
import { compares } from "./comparisons.ts";
import { capital, formatTime } from "./format.ts";
import { formatBytes } from "./nodes.ts";
import {
  describeSwitch,
  isSwitching,
  switchGoesOn,
  switchTrouble,
  switchWaits,
  wasLive,
} from "./switches.ts";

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

/** Such as "212 accounts: 64 live, 116 here, 3 need you". */
export function countWords(s: OldServer): string {
  const n = (...of: Group[]) =>
    s.stands.filter((x) => of.includes(standsIn[x.stand])).reduce((sum, x) => sum + x.accounts, 0);
  const parts = [
    [n("live"), "live"],
    [n("ready", "here"), "here"],
    [n("way"), "on their way"],
    [n("need"), n("need") === 1 ? "needs you" : "need you"],
  ]
    .filter(([x]) => x !== 0)
    .map(([x, what]) => `${x} ${what}`);
  const all = `${s.accounts} ${s.accounts === 1 ? "account" : "accounts"}`;
  return parts.length > 0 ? `${all}: ${parts.join(", ")}` : all;
}

/** Whether something is done for one of the accounts' switches. */
export const switches = (accounts: readonly OldAccount[] | undefined) =>
  accounts?.some((a) => switchGoesOn(a.move?.switch)) ?? false;

/** Whether the page has to be read again soon. */
export const oldServerGoesOn = (s: OldServer | undefined) =>
  s !== undefined && (s.looking || (under(s) > 0 && !s.paused));

/** Where accounts stand on their way, as somebody chooses among them (ADR-0085, decision 5). */
export type Group = "need" | "there" | "way" | "here" | "ready" | "live";

/** The groups in their order, with what they are called. */
export const groups: { id: Group; name: string; tone: Tallied["tone"] }[] = [
  { id: "live", name: "Live here", tone: "success" },
  { id: "ready", name: "Ready to switch over", tone: "primary" },
  { id: "here", name: "Here, not compared", tone: "primary" },
  { id: "way", name: "On their way", tone: "primary" },
  { id: "need", name: "Need you", tone: "danger" },
  { id: "there", name: "Still to come", tone: "neutral" },
];

const standsIn: Record<MoveStand, Group> = {
  [MoveStand.UNSPECIFIED]: "there",
  [MoveStand.NEEDS_SOMEBODY]: "need",
  [MoveStand.COMING]: "way",
  [MoveStand.SWITCHING]: "way",
  [MoveStand.HERE]: "here",
  [MoveStand.READY]: "ready",
  [MoveStand.LIVE]: "live",
};

/** Where an account stands. The server says it, so that the list of old servers counts in the same way. */
export const groupOf = (a: Pick<OldAccount, "move">): Group =>
  standsIn[a.move?.stand ?? MoveStand.UNSPECIFIED] ?? "there";

/** How many there are in each group. */
export function countGroups(accounts: readonly Pick<OldAccount, "move">[]): Record<Group, number> {
  const n: Record<Group, number> = { need: 0, there: 0, way: 0, here: 0, ready: 0, live: 0 };
  for (const a of accounts) n[groupOf(a)]++;
  return n;
}

/** Where an account is on its way, in a few words. */
export function whereWords(a: Pick<OldAccount, "move">): string {
  const m = a.move;
  const s = m?.switch;
  switch (groupOf(a)) {
    case "need":
      if (!m) break;
      if (m.state === MoveState.LOOKED) return "Something has to be decided";
      if (m.state === MoveState.UNUSABLE) return "It cannot be taken";
      if (m.state === MoveState.FAILED) return "It broke off";
      if (switchTrouble(s))
        return s?.here ? "Not all of its switch worked" : "Its switch did not work";
      return "Something is worse here";
    case "way":
      if (!m) break;
      if (m.stand === MoveStand.SWITCHING)
        return switchWaits(s) && s?.notBefore
          ? `Switched over on ${formatTime(s.notBefore)}`
          : (describeSwitch(s)?.label ?? "Is switched over");
      return m.state === MoveState.WAITING
        ? "In the queue"
        : `${capital(shortWords(m))}${m.bytesRead > 0n ? `, ${formatBytes(m.bytesRead)} so far` : ""}`;
    case "here":
      if (m?.again) return "Gets what has changed";
      return compares(m?.comparison) ? "Here, and is being compared" : "Here";
    case "ready":
      if (m?.again) return "Gets what has changed";
      return m?.comparison?.word === ComparisonWord.DIFFERENT
        ? "Ready, and some of it looks different"
        : "Ready to switch over";
    case "live":
      return m?.liveAt ? `Live since ${formatTime(m.liveAt)}` : "Live here";
  }
  return "Not here yet";
}

/** Whether an account can be put into the queue. */
export const canCome = (a: OldAccount) =>
  a.move === undefined ||
  (!a.move.projectId && (a.move.state === MoveState.LOOKED || a.move.state === MoveState.UNUSABLE));

/** Whether what has changed can be fetched for it, without anything being asked first. */
export const canFetch = (a: OldAccount) =>
  a.move?.state === MoveState.MOVED && !isSwitching(a.move.switch) && !wasLive(a.move);

export type Sorting = "need" | "name" | "size" | "domain";

const order: Group[] = ["need", "way", "ready", "here", "there", "live"];

/** The accounts that are looked for, in the order that is wanted. */
export function find(
  accounts: readonly OldAccount[],
  words: string,
  group: Group | "all",
  by: Sorting,
): OldAccount[] {
  const wanted = words.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const text = (a: OldAccount) =>
    [a.user, a.domain, ...a.domains, a.package, a.owner].join(" ").toLowerCase();
  const out = accounts.filter(
    (a) => (group === "all" || groupOf(a) === group) && wanted.every((w) => text(a).includes(w)),
  );
  const name = (a: OldAccount, b: OldAccount) => a.user.localeCompare(b.user);
  if (by === "size") return out.sort((a, b) => Number(b.bytes - a.bytes) || name(a, b));
  if (by === "domain") return out.sort((a, b) => a.domain.localeCompare(b.domain) || name(a, b));
  if (by === "name") return out.sort(name);
  return out.sort((a, b) => order.indexOf(groupOf(a)) - order.indexOf(groupOf(b)) || name(a, b));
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
