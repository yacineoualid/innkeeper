// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import {
  type Backup,
  type BackupDatabase,
  type GetPageViewsResponse,
  InstallationState,
  PageViewSpan,
  type Site,
  SiteKind,
  type SitePageViews,
  SitePicture,
  SiteState,
  type SiteTraffic,
} from "@innkeeper/api";
import type { Bar, Night, Tone } from "@innkeeper/ui";
import { usable } from "./backups.ts";
import { dayIn, inWords, sentence } from "./format.ts";

/** How a site is, for whoever has it. */
export type SiteHow =
  | "up"
  | "ready"
  | "down"
  | "closed"
  | "copy"
  | "waits"
  | "making"
  | "not_made"
  | "starting"
  | "off"
  | "faulty";

export interface SiteStatus {
  how: SiteHow;
  label: string;
  tone: Tone;
  /** What else there is to say, as a sentence; often empty. */
  detail: string;
}

/** How a site is: what its server made of it, and what came of asking it (ADR-0029). */
export function siteStatus(
  site: Pick<Site, "state" | "reason" | "message" | "locked" | "installation" | "domains" | "copy">,
  traffic?: Pick<SiteTraffic, "watched" | "health">,
): SiteStatus {
  const { installation } = site;
  if (site.reason === "Suspended") {
    return { how: "off", label: "Switched off", tone: "neutral", detail: "" };
  }
  if (installation) {
    return installation.state === InstallationState.FAILED
      ? {
          how: "not_made",
          label: site.copy ? "Could not be copied" : "Could not be set up",
          tone: "danger",
          detail: "",
        }
      : {
          how: "making",
          label: site.copy ? "Being copied" : "Being set up",
          tone: "info",
          detail: "",
        };
  }
  if (site.state === SiteState.FAILED || site.state === SiteState.DEGRADED) {
    const why = site.message ? sentence(site.message) : "The server gave no details.";
    return {
      how: "faulty",
      label: site.state === SiteState.FAILED ? "Does not work" : "Works in part",
      tone: site.state === SiteState.FAILED ? "danger" : "warning",
      detail: site.reason ? `${why} (${site.reason})` : why,
    };
  }
  const problem = traffic?.watched ? traffic.health?.problem : "";
  if (problem && !site.locked) {
    return { how: "down", label: "Does not work", tone: "danger", detail: sentence(problem) };
  }
  if (site.state === SiteState.WAITING || site.state === SiteState.APPLYING) {
    return {
      how: "starting",
      label: "One moment",
      tone: "info",
      detail: "Its server takes the last change.",
    };
  }
  if (site.copy) {
    return {
      how: "copy",
      label: site.locked ? "A copy" : "A copy, open to everybody",
      tone: "neutral",
      detail: "",
    };
  }
  if (site.locked) {
    return { how: "closed", label: "Closed to visitors", tone: "neutral", detail: "" };
  }
  if (site.domains.some((d) => d.primary && d.proof)) {
    return {
      how: "waits",
      label: "Waits for you",
      tone: "warning",
      detail: "Somebody has to show whose the domain is.",
    };
  }
  // Asked and it answered, or not asked yet.
  return traffic?.watched && traffic.health
    ? { how: "up", label: "Up", tone: "success", detail: "" }
    : { how: "ready", label: "Ready", tone: "success", detail: "" };
}

/** One sentence about all sites, such as "Seven of your sites are up, one is closed, and one does not work." */
export function howSites(all: readonly SiteStatus[]): string {
  const good = (s: SiteStatus) => s.how === "up" || s.how === "ready";
  const n = all.length;
  const count = (pick: (s: SiteStatus) => boolean) => all.filter(pick).length;
  if (n === 0) return "";
  const up = count(good);
  if (up === n) {
    return n === 1
      ? "Your site is up."
      : n === 2
        ? "Both of your sites are up."
        : `All of your ${inWords(n).toLowerCase()} sites are up.`;
  }
  const down = count((s) => s.how === "down" || s.how === "faulty" || s.how === "not_made");
  const closed = count((s) => s.how === "closed");
  const copies = count((s) => s.how === "copy");
  const off = count((s) => s.how === "off");
  const waits = count((s) => s.how === "waits");
  const soon = n - up - down - closed - copies - off - waits;
  const parts = (
    [
      [up, "is up", "are up"],
      [soon, "is being set up", "are being set up"],
      [closed, "is closed to visitors", "are closed to visitors"],
      [copies, "is a copy", "are copies"],
      [off, "is switched off", "are switched off"],
      [waits, "waits for you", "wait for you"],
      [down, "does not work", "do not work"],
    ] as const
  )
    .filter(([k]) => k > 0)
    .map(([k, one, many]) => [k, k === 1 ? one : many] as const);
  if (n === 1) return `Your site ${parts[0]?.[1]}.`;
  const [first, ...rest] = parts.map(([k, is], i) => {
    if (i > 0) return `${inWords(k).toLowerCase()} ${is}`;
    return parts.length === 1 && k === 2 && n === 2
      ? `Both of your sites ${is}`
      : parts.length === 1
        ? `All of your ${inWords(k).toLowerCase()} sites ${is}`
        : `${inWords(k)} of your sites ${is}`;
  });
  if (rest.length === 0) return `${first}.`;
  const last = rest.pop();
  return `${[first, ...rest].join(", ")}${rest.length > 0 ? "," : ""} and ${last}.`;
}

/** What of a list comes first: what does not work, and then by name. */
export const byTrouble = (a: { site: Site; is: SiteStatus }, b: { site: Site; is: SiteStatus }) =>
  Number(isStuck(b.is)) - Number(isStuck(a.is)) || a.site.name.localeCompare(b.site.name);

/** Whether its page has something to do before anything else. */
export const isStuck = (s: SiteStatus) => ["down", "faulty", "not_made", "waits"].includes(s.how);

/** Where people find a site: at its main domain, or else at the address that it has to begin with. */
export function addressOf(site: Pick<Site, "domains" | "previewDomain">): string {
  const main = site.domains.find((d) => d.primary) ?? site.domains.find((d) => !d.redirectTo);
  if (main?.certificateNotAfter && !main.name.startsWith("*.")) return main.name;
  return site.previewDomain || main?.name || "";
}

/** What a site runs, in the words of whoever has it. */
export function runsOn(site: Pick<Site, "kind" | "phpVersion" | "appName" | "wordpress">): string {
  if (site.kind === SiteKind.APP) return site.appName ? `The app ${site.appName}` : "An app";
  if (site.kind === SiteKind.PHP) {
    return site.wordpress ? `WordPress, on PHP ${site.phpVersion}` : `PHP ${site.phpVersion}`;
  }
  return "Files, as they are";
}

/** Whether there is something to see of a site now. */
export const isVisible = (site: Pick<Site, "picture">) =>
  site.picture !== SitePicture.DOOR && site.picture !== SitePicture.UNSPECIFIED;

/** The page views of a site in the last 14 days, the last 24 hours last. */
export function viewsOf(all: readonly SitePageViews[] | undefined, siteId: string): number[] {
  const days = all?.find((v) => v.siteId === siteId)?.days ?? [];
  return days.length > 0 ? days.map(Number) : Array(14).fill(0);
}

export const describeTrend = (views: readonly number[]) =>
  `Page views of the last 14 days, from ${views[0]?.toLocaleString() ?? 0} to ${views.at(-1)?.toLocaleString() ?? 0}`;

/** The spans of page views to choose from. */
export const spans = [
  { value: "days", label: "14 days", span: PageViewSpan.DAYS, unit: "Day", said: "14 days" },
  { value: "weeks", label: "3 months", span: PageViewSpan.WEEKS, unit: "Week", said: "13 weeks" },
  {
    value: "months",
    label: "A year",
    span: PageViewSpan.MONTHS,
    unit: "Month",
    said: "12 months",
  },
] as const;

export type SpanName = (typeof spans)[number]["value"];

/** A day of the calendar such as 2026-12-18, wherever the reader is. */
const calendarDay = (day: string, options: Intl.DateTimeFormatOptions) =>
  new Date(`${day}T00:00:00Z`).toLocaleDateString(undefined, { ...options, timeZone: "UTC" });

/** The columns for what the server counted. */
export function viewBars(res: GetPageViewsResponse, span: SpanName): Bar[] {
  return res.steps.map((s) => ({
    name:
      span === "months"
        ? calendarDay(s.from, { month: "long", year: "numeric" })
        : `${span === "weeks" ? "Week of " : ""}${calendarDay(s.from, { day: "numeric", month: "long" })}`,
    value: Number(s.views),
  }));
}

/** Such as "in the last 14 days, 212 more than before". */
export function compareViews(res: Pick<GetPageViewsResponse, "more">, said: string): string {
  const n = res.more === undefined ? undefined : Number(res.more);
  if (n === undefined) return `in the last ${said}`;
  if (n === 0) return `in the last ${said}, as many as before`;
  return `in the last ${said}, ${Math.abs(n).toLocaleString()} ${n > 0 ? "more" : "fewer"} than before`;
}

const sameDay = (a: Date, b: Date) => a.toDateString() === b.toDateString();

/** The last seven nights and what was kept in them. The night to a day is that day's. */
export function nightsOf(backups: readonly Backup[], now = new Date()): Night[] {
  const made = backups
    .filter((b) => usable(b) && b.startedAt)
    .map((b) => timestampDate(b.startedAt as NonNullable<Backup["startedAt"]>));
  // Before it is their time, tonight's is not missing: the week ends with the last night that was.
  const today = made.some((d) => sameDay(d, now)) ? 0 : 1;
  return Array.from({ length: 7 }, (_, i) => {
    const day = new Date(now.getFullYear(), now.getMonth(), now.getDate() - today - 6 + i);
    return {
      day: day.toLocaleDateString(undefined, { weekday: "short" }),
      kept: made.some((d) => sameDay(d, day)),
    };
  });
}

/** The last backup that can be used, which is the newest: the list has them so. */
export const lastBackup = (backups: readonly Backup[]) =>
  backups.find((b) => usable(b) && b.startedAt);

/** A time of the day, such as "18:55", as the reader writes it. */
export const clockTime = (d: Date) =>
  d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });

const daysAgo = (at: Date, now: Date) =>
  Math.round(
    (new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime() -
      new Date(at.getFullYear(), at.getMonth(), at.getDate()).getTime()) /
      86_400_000,
  );

/**
 * Which copy it is, within a sentence: "last night, 02:14", "today, 15:20", "Tuesday, 02:14" or
 * "23 December, 02:14".
 */
export function whichNight(b: Pick<Backup, "startedAt">, now = new Date()): string {
  const at = b.startedAt ? timestampDate(b.startedAt) : now;
  const days = daysAgo(at, now);
  const day =
    days <= 0
      ? at.getHours() < 7
        ? "last night"
        : "today"
      : days < 7
        ? at.toLocaleDateString(undefined, { weekday: "long" })
        : at.toLocaleDateString(undefined, { day: "numeric", month: "long" });
  return `${day}, ${clockTime(at)}`;
}

/** The same without the time for last night, as everybody knows which that is. */
export const thatNight = (b: Pick<Backup, "startedAt">, now = new Date()) =>
  whichNight(b, now).replace(/^last night, .*/, "last night");

/** Since when something is, within a sentence: "07:30", "yesterday, 18:55" or "23 December". */
export function sinceWhen(at: Date, now = new Date()): string {
  const days = daysAgo(at, now);
  if (days <= 0) return clockTime(at);
  if (days === 1) return `yesterday, ${clockTime(at)}`;
  if (days < 7) return at.toLocaleDateString(undefined, { weekday: "long" });
  return at.toLocaleDateString(undefined, { day: "numeric", month: "long" });
}

/** When something was, to the minute: "today, 09:11", "yesterday, 09:11" or "28 December, 16:20". */
export function atWhen(at: Date, now = new Date()): string {
  const days = daysAgo(at, now);
  const day = days <= 0 ? "today" : days === 1 ? "yesterday" : dayIn(at, now);
  return `${day}, ${clockTime(at)}`;
}

/**
 * The folder with a site's files, from the home of its project. A program often has parts beside the folder that
 * visitors get to, so it is the folder of the whole site if there is one.
 */
export function filesOf(site: Pick<Site, "name" | "documentRoot">): string {
  const root = site.documentRoot.replace(/^\/home\/[^/]+\//, "");
  const own = `sites/${site.name}`;
  return root.startsWith(`${own}/`) ? own : root;
}

const bare = (s: string) => s.toLowerCase().replace(/[^a-z0-9]/g, "");

/** The databases that are a site's, as far as their names say it: Innkeeper gives them that of the site. */
export function databasesOf(
  site: Pick<Site, "name">,
  all: readonly BackupDatabase[],
): BackupDatabase[] {
  const same = all.filter((d) => bare(d.name).endsWith(bare(site.name)));
  return same.length > 0 || all.length !== 1 ? same : [...all];
}

/** When something was, in as few words as are clear: "08:02", "Yesterday", "Sunday" or "23 Dec". */
export function lately(at: Date, now = new Date()): string {
  const days = daysAgo(at, now);
  if (days <= 0) return clockTime(at);
  if (days === 1) return "Yesterday";
  if (days < 7) return at.toLocaleDateString(undefined, { weekday: "long" });
  return at.toLocaleDateString(undefined, { day: "numeric", month: "short" });
}

/** The heading of a day: "Today", "Yesterday" or "Sunday, 27 December". */
export function dayHeading(at: Date, now = new Date()): string {
  if (sameDay(at, now)) return "Today";
  if (sameDay(at, new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1))) {
    return "Yesterday";
  }
  return at.toLocaleDateString(undefined, { weekday: "long", day: "numeric", month: "long" });
}
