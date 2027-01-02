// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import {
  type ReadWordPressTryResponse,
  type WordPressFault,
  WordPressFaultKind,
  type WordPressJob,
  WordPressJobKind,
  WordPressTriedKind,
  WordPressTriedState,
  type WordPressTriedUpdate,
  type WordPressTry,
  WordPressTryOutcome,
  WordPressTryState,
} from "@innkeeper/api";
import { listed } from "./siteCopies.ts";

/** Updates of WordPress that are tried on a copy first (ADR-0088), in words. */

export const tryRuns = (t?: WordPressTry) => t !== undefined && t.state !== WordPressTryState.ENDED;

export const madeIn = (t: WordPressTry) =>
  t.updates.filter((u) => u.state === WordPressTriedState.GOOD);

/** What stayed out of the site: it made something worse, or could not be made. */
export const heldIn = (t: WordPressTry) =>
  t.updates.filter(
    (u) => u.state === WordPressTriedState.WORSE || u.state === WordPressTriedState.FAILED,
  );

const kinds: Record<WordPressTriedKind, string> = {
  [WordPressTriedKind.UNSPECIFIED]: "",
  [WordPressTriedKind.CORE]: "core",
  [WordPressTriedKind.PLUGIN]: "plugin",
  [WordPressTriedKind.THEME]: "theme",
};

/** Its id among the updates that there are (wordpress.ts). */
export const updateIdOf = (u: WordPressTriedUpdate) =>
  u.kind === WordPressTriedKind.CORE ? "core" : `${kinds[u.kind]}:${u.name}`;

/** What goes on after "the page Checkout". */
export function faultText(f: WordPressFault): string {
  const names = listed(f.names);
  switch (f.kind) {
    case WordPressFaultKind.FAILS:
      return f.is > 0
        ? `answers with the error ${f.is}`
        : `does not work: ${names || "it did not answer"}`;
    case WordPressFaultKind.LEADS:
      return `leads to ${names}`;
    case WordPressFaultKind.SAYS:
      return `shows an error of PHP: ${names}`;
    case WordPressFaultKind.RAW:
      return `shows [${f.names.join("], [")}] in place of what belongs there`;
    case WordPressFaultKind.FIELDS:
      return `lacks what one can fill in or press: ${names}`;
    case WordPressFaultKind.PAYS:
      return `no longer offers to pay with ${names}`;
    case WordPressFaultKind.PARTS:
      return names ? `lacks the files ${names}` : "has no style any more";
    case WordPressFaultKind.WORDS:
      return `has lost ${Math.max(f.was - f.is, 0)} of its ${f.was} lines`;
    case WordPressFaultKind.TITLE:
      return "has no title any more";
    default:
      return "is worse";
  }
}

/** Why an update stayed out, as sentences. */
export function whyHeld(u: WordPressTriedUpdate): string[] {
  if (u.state === WordPressTriedState.FAILED) return [u.problem || "It could not be updated."];
  return u.worse.flatMap((w) =>
    w.faults.map((f) => `With it, the page ${w.title || w.path} ${faultText(f)}.`),
  );
}

/** The steps of a try, with the one where it is. */
export function trySteps(t: WordPressTry, site: string): { at: number; steps: string[] } {
  const at = {
    [WordPressTryState.UNSPECIFIED]: 0,
    [WordPressTryState.COPYING]: 0,
    [WordPressTryState.TRYING]: 1,
    [WordPressTryState.UPDATING]: 2,
    [WordPressTryState.ENDED]: 3,
  }[t.state];
  return {
    at,
    steps: [`Make a copy of ${site}`, "Try the updates there", `Make the good ones on ${site}`],
  };
}

/** What came of a try, in a title and a tone. */
export function describeTry(
  t: WordPressTry,
  site: string,
): { tone: "success" | "warning" | "danger" | "info"; title: string } {
  const held = heldIn(t).length;
  switch (t.outcome) {
    case WordPressTryOutcome.UPDATED:
      return held === 0
        ? { tone: "success", title: `${site} is up to date, and works` }
        : {
            tone: "warning",
            title: held === 1 ? "One update stayed out" : `${held} updates stayed out`,
          };
    case WordPressTryOutcome.HELD:
      return { tone: "warning", title: `${site} stays as it is` };
    case WordPressTryOutcome.PUT_BACK:
      return { tone: "warning", title: `All was well on the copy, but not on ${site}` };
    case WordPressTryOutcome.STOPPED:
      return { tone: "info", title: "You have stopped trying the updates" };
    default:
      return { tone: "danger", title: "The updates could not be tried" };
  }
}

/** Whether what came of the last try is still worth telling: for a day, or as long as something waits. */
export function triedIsNews(r: ReadWordPressTryResponse | undefined, now = Date.now()): boolean {
  const last = r?.last;
  if (!last?.endedAt || last.outcome === WordPressTryOutcome.STOPPED) return false;
  if (!last.settled && heldIn(last).length > 0) return true;
  return now - timestampDate(last.endedAt).getTime() < 24 * 60 * 60_000;
}

/** The paths in a text with one in each line. */
export const pathsIn = (text: string) =>
  text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

/** Whether a job of a site is the one that its last try has made: then the try tells of it. */
export function madeByTry(job: WordPressJob, last?: WordPressTry): boolean {
  if (!last || job.kind !== WordPressJobKind.UPDATE || !job.startedAt || !last.startedAt)
    return false;
  const began = timestampDate(job.startedAt).getTime();
  const ended = last.endedAt ? timestampDate(last.endedAt).getTime() : Number.POSITIVE_INFINITY;
  return (
    last.updates.length > 0 && began >= timestampDate(last.startedAt).getTime() && began <= ended
  );
}
