// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  ProcessKind,
  ProcessRunSchema,
  ProcessRunState,
  ProcessSchema,
  ProcessState,
  SiteSchema,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  type HowItRuns,
  howItRuns,
  nextWhen,
  runsText,
  runsWent,
  scheduleWords,
  whatIsInContainers,
  whatItRuns,
} from "./runs.ts";

const now = new Date(2026, 11, 31, 12, 0);
const at = (day: number, hour: number, month = 11) =>
  timestampFromDate(new Date(2026, month, day, hour));

it("says in a word how something runs", () => {
  const of = (state: ProcessState, more = {}) => howItRuns({ state, reason: "", ...more }, now);
  expect(of(ProcessState.READY)).toEqual({ label: "Runs", tone: "good" });
  const job = { kind: ProcessKind.SCHEDULED, nextRuns: [at(31, 18)] };
  expect(of(ProcessState.READY, job)).toMatchObject({ label: "Waits", tone: "good" });
  expect(of(ProcessState.READY, job).more).toMatch(/^Next at /);
  expect(of(ProcessState.APPLYING, job).label).toBe("Being set up");
  expect(of(ProcessState.APPLYING).label).toBe("Starts");
  expect(of(ProcessState.DEGRADED)).toEqual({ label: "Has trouble", tone: "bad" });
  expect(of(ProcessState.FAILED)).toEqual({ label: "Does not run", tone: "bad" });
  expect(of(ProcessState.STOPPED)).toEqual({ label: "Stopped", tone: "quiet" });
  // Whatever its state says: nothing of a suspended project runs.
  expect(of(ProcessState.FAILED, { reason: "Suspended" }).label).toBe("Suspended");
});

it("says when something comes", () => {
  expect(nextWhen(at(31, 18), now)).toMatch(/^at /);
  expect(nextWhen(at(32, 6), now)).toMatch(/^tomorrow at /);
  expect(nextWhen(at(34, 6), now)).toMatch(/^on .* at /);
});

describe("a schedule in words", () => {
  it.each([
    ["* * * * *", "every minute"],
    ["*/15 * * * *", "every 15 minutes"],
    ["7 * * * *", "once an hour"],
    ["@hourly", "once an hour"],
    ["0 6 * * *", "each day at 06:00 (UTC)"],
    ["30 18 * * 1-5", "from Monday to Friday at 18:30 (UTC)"],
    ["5 0 * * 0", "each Sunday at 00:05 (UTC)"],
    ["5 0 * * 7", "each Sunday at 00:05 (UTC)"],
    ["@weekly", "each Sunday at 00:00 (UTC)"],
    ["0 4 1 * *", "on the first of each month at 04:00 (UTC)"],
    // All others as they are, and none in words that are not quite right.
    ["0 6,18 * * *", "by 0 6,18 * * * (UTC)"],
    ["0 4 1 * 1", "by 0 4 1 * 1 (UTC)"],
    ["0 4 * 2 *", "by 0 4 * 2 * (UTC)"],
  ])("%s", (schedule, says) => {
    expect(scheduleWords(schedule, "", "Europe/Berlin")).toBe(says);
  });

  it("has no time zone if that is the reader's", () => {
    expect(scheduleWords("0 6 * * *", "Europe/Berlin", "Europe/Berlin")).toBe("each day at 06:00");
  });
});

it("says what something is, and where visitors get to it", () => {
  const process = (kind: ProcessKind, settings = {}) =>
    create(ProcessSchema, { id: "p1", kind, settings });
  const web = process(ProcessKind.WEB);
  expect(whatItRuns(web, [])).toBe("An app. No site leads to it yet");
  const sites = [
    create(SiteSchema, { id: "s1", name: "a", previewDomain: "a.example", appProcessId: "p1" }),
    create(SiteSchema, { id: "s2", name: "b", pathRoutes: [{ prefix: "/api", processId: "p1" }] }),
  ];
  expect(whatItRuns(web, sites.slice(1))).toBe("An app. It answers at b/api");
  expect(whatItRuns(web, sites)).toBe("An app. It answers at a.example, and at one more");
  expect(whatItRuns(process(ProcessKind.WORKER), [])).toBe("A worker");
  expect(whatItRuns(process(ProcessKind.SCHEDULED, { schedule: "* * * * *" }), [])).toBe(
    "A job, every minute",
  );
  const parts = [{}, {}] as never;
  expect(whatIsInContainers({ id: "c1", services: parts }, [])).toBe(
    "In containers, with two parts",
  );
});

it("says of all what runs, and what does not", () => {
  const of = (tones: string) =>
    runsText(
      [...tones].map(
        (t): HowItRuns => ({
          label: "",
          tone: t === "g" ? "good" : t === "b" ? "bad" : "quiet",
        }),
      ),
    );
  expect(of("")).toBe("Nothing runs here besides the websites.");
  expect(of("g")).toBe("One thing runs here besides the websites.");
  expect(of("gggb")).toBe("Three things run here besides the websites, and one has trouble.");
  expect(of("ggqb")).toBe(
    "Two things run here besides the websites, one is stopped, and one has trouble.",
  );
  expect(of("bb")).toBe("Two things have trouble.");
  expect(of("q")).toBe("One thing is stopped.");
});

it("says how the last runs of a job went", () => {
  const run = (state: ProcessRunState, day = 30) =>
    create(ProcessRunSchema, { state, startedAt: at(day, 6) });
  const { SUCCEEDED, FAILED, TIMED_OUT, STOPPED } = ProcessRunState;
  expect(runsWent([], now)).toBe("It has not run yet.");
  expect(runsWent([run(SUCCEEDED)], now)).toBe("Its only run so far went well.");
  expect(runsWent([run(FAILED)], now)).toBe("Its only run so far failed.");
  // Somebody stopped one: that is no fault of its own.
  expect(runsWent([run(SUCCEEDED), run(STOPPED)], now)).toBe("The last two runs went well.");
  expect(runsWent([run(SUCCEEDED), run(TIMED_OUT, 19)], now)).toMatch(
    /^Of the last two runs, one failed, on .*19\.$/,
  );
  expect(runsWent([run(FAILED, 30), run(FAILED, 19), run(SUCCEEDED, 18)], now)).toMatch(
    /^Of the last three runs, two failed, the last time on .*30\.$/,
  );
});
