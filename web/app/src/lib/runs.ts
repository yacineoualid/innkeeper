// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import {
  type ContainerApp,
  type Process,
  ProcessKind,
  type ProcessRun,
  ProcessRunState,
  ProcessState,
  type Site,
} from "@innkeeper/api";
import { siteAddress, sitesOf } from "./catalogue.ts";
import { capital, dayIn, inWords } from "./format.ts";
import { clockTime } from "./glance.ts";
import { runtimeLabel } from "./processes.ts";

// What runs in a project besides its websites, in words: its own apps, workers and jobs, and what comes in containers.

/** How something runs now: a word or two, and what more there is to say in as few. */
export interface HowItRuns {
  label: string;
  tone: "good" | "bad" | "wait" | "quiet";
  more?: string;
}

export function howItRuns(
  p: Pick<Process, "state" | "reason"> & Partial<Pick<Process, "kind" | "nextRuns">>,
  now = new Date(),
): HowItRuns {
  if (p.reason === "Suspended") return { label: "Suspended", tone: "quiet" };
  const job = p.kind === ProcessKind.SCHEDULED;
  switch (p.state) {
    case ProcessState.READY: {
      if (!job) return { label: "Runs", tone: "good" };
      const next = p.nextRuns?.[0];
      return { label: "Waits", tone: "good", more: next && `Next ${nextWhen(next, now)}` };
    }
    case ProcessState.DEGRADED:
      return { label: "Has trouble", tone: "bad" };
    case ProcessState.FAILED:
      return { label: "Does not run", tone: "bad" };
    case ProcessState.STOPPED:
      return { label: "Stopped", tone: "quiet" };
    case ProcessState.WAITING:
    case ProcessState.APPLYING:
      return { label: job ? "Being set up" : "Starts", tone: "wait" };
    default:
      return { label: "Not known", tone: "quiet" };
  }
}

/** When something comes, within a sentence: "at 06:00", "tomorrow at 06:00" or "on 12 December at 06:00". */
export function nextWhen(ts: Timestamp, now = new Date()): string {
  const at = timestampDate(ts);
  const midnight = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const days = Math.round((midnight(at) - midnight(now)) / 86_400_000);
  const time = `at ${clockTime(at)}`;
  return days <= 0 ? time : days === 1 ? `tomorrow ${time}` : `on ${dayIn(at, now)} ${time}`;
}

const weekdays = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

/** cron's five fields in words, as far as they are of the usual kinds; undefined for all others. */
function plainSchedule(schedule: string): { says: string; at?: string } | undefined {
  const s = schedule.trim().replace(/\s+/g, " ");
  if (s === "* * * * *") return { says: "every minute" };
  const often = /^\*\/(\d+) \* \* \* \*$/.exec(s);
  if (often) return { says: `every ${often[1]} minutes` };
  if (s === "@hourly" || /^\d+ \* \* \* \*$/.test(s)) return { says: "once an hour" };
  if (s === "@daily" || s === "@midnight") return { says: "each day", at: "00:00" };
  if (s === "@weekly") return { says: "each Sunday", at: "00:00" };
  if (s === "@monthly") return { says: "on the first of each month", at: "00:00" };
  const day = /^(\d+) (\d+) (\S+) \* (\S+)$/.exec(s);
  if (!day) return undefined;
  const [, minute = "", hour = "", date, week = ""] = day;
  const at = `${hour.padStart(2, "0")}:${minute.padStart(2, "0")}`;
  if (date === "*" && week === "*") return { says: "each day", at };
  if (date === "*" && week === "1-5") return { says: "from Monday to Friday", at };
  if (date === "*" && /^[0-7]$/.test(week)) {
    return { says: `each ${weekdays[Number(week) % 7]}`, at };
  }
  if (date === "1" && week === "*") return { says: "on the first of each month", at };
  return undefined;
}

const here = () => Intl.DateTimeFormat().resolvedOptions().timeZone;

/** When a job runs, within a sentence: "each day at 06:00", with its time zone if that is not the reader's. */
export function scheduleWords(schedule: string, timeZone: string, mine = here()): string {
  const plain = plainSchedule(schedule);
  const zone = timeZone || "UTC";
  if (plain && !plain.at) return plain.says;
  const elsewhere = zone === mine ? "" : ` (${zone})`;
  return plain ? `${plain.says} at ${plain.at}${elsewhere}` : `by ${schedule}${elsewhere}`;
}

const hostOf = (s: Site) => siteAddress(s)?.replace("https://", "") ?? s.name;

/** Where visitors get to a web app: the sites that it answers, and the parts of others. */
function answersAt(id: string, sites: readonly Site[]): string {
  const whole = sites.filter((s) => s.appProcessId === id).map(hostOf);
  const parts = sites.flatMap((s) =>
    s.pathRoutes.filter((r) => r.processId === id).map((r) => `${hostOf(s)}${r.prefix}`),
  );
  const all = [...whole, ...parts];
  if (all.length === 0) return "No site leads to it yet";
  const [first = "", ...more] = all;
  return `It answers at ${first}${more.length > 0 ? `, and at ${inWords(more.length).toLowerCase()} more` : ""}`;
}

/** What a process is, in a line. */
export function whatItRuns(p: Process, sites: readonly Site[]): string {
  const runtime = runtimeLabel(p.settings?.runtime);
  const known = runtime === "No runtime" ? "" : runtime;
  switch (p.kind) {
    case ProcessKind.WEB:
      return `${known ? `A ${known} app` : "An app"}. ${answersAt(p.id, sites)}`;
    case ProcessKind.SCHEDULED:
      return `A job, ${scheduleWords(p.settings?.schedule ?? "", p.settings?.timeZone ?? "")}`;
    default:
      return `A worker${known && `, with ${known}`}`;
  }
}

/** The same for an app in containers. */
export function whatIsInContainers(
  app: Pick<ContainerApp, "id" | "services" | "catalog">,
  sites: Site[],
): string {
  const n = app.services.length;
  const what = `${app.catalog ? `${app.catalog.name} from our list` : "In containers"}${n > 1 ? `, with ${inWords(n).toLowerCase()} parts` : ""}`;
  const [site] = sitesOf(sites, app.id);
  return site ? `${what}, at ${hostOf(site)}` : what;
}

/** All that runs, in a sentence. */
export function runsText(all: readonly HowItRuns[]): string {
  if (all.length === 0) return "Nothing runs here besides the websites.";
  const bad = all.filter((h) => h.tone === "bad").length;
  const still = all.filter((h) => h.tone === "quiet").length;
  const run = all.length - bad - still;
  const things = (n: number) => (n === 1 ? "one thing" : `${inWords(n).toLowerCase()} things`);
  const parts = [
    run > 0 && `${things(run)} ${run === 1 ? "runs" : "run"} here besides the websites`,
    still > 0 &&
      `${run > 0 ? inWords(still).toLowerCase() : things(still)} ${still === 1 ? "is" : "are"} stopped`,
    bad > 0 &&
      `${run + still > 0 ? inWords(bad).toLowerCase() : things(bad)} ${bad === 1 ? "has" : "have"} trouble`,
  ].filter((p) => !!p) as string[];
  const last = parts.pop() ?? "";
  return `${capital(parts.length > 0 ? `${parts.join(", ")}, and ${last}` : last)}.`;
}

const failed = new Set([
  ProcessRunState.FAILED,
  ProcessRunState.TIMED_OUT,
  ProcessRunState.OUT_OF_MEMORY,
]);

/** Whether a run of a job went wrong. */
export const wentWrong = (r: Pick<ProcessRun, "state">) => failed.has(r.state);

/** How a job's last runs went, in a sentence. They are the newest first. */
export function runsWent(runs: readonly ProcessRun[], now = new Date()): string {
  if (runs.length === 0) return "It has not run yet.";
  const bad = runs.filter(wentWrong);
  const of =
    runs.length === 1
      ? "Its only run so far"
      : `The last ${inWords(runs.length).toLowerCase()} runs`;
  if (bad.length === 0) return `${of} went well.`;
  if (runs.length === 1) return `${of} failed.`;
  const last = bad[0]?.startedAt;
  const when =
    last && ` ${bad.length > 1 ? "the last time " : ""}on ${dayIn(timestampDate(last), now)}`;
  return `Of the last ${inWords(runs.length).toLowerCase()} runs, ${inWords(bad.length).toLowerCase()} failed${when ? `,${when}` : ""}.`;
}
