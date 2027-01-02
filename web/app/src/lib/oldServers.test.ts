// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  ComparisonState,
  ComparisonWord,
  GetMoveResponseSchema,
  MoveSchema,
  MoveStand,
  MoveState,
  OldServerSchema,
  SwitchJob,
  SwitchState,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { comparedWords, worseWords } from "./comparisons.ts";
import { itsWay } from "./moves.ts";
import { countGroups, countWords, groupOf, whereWords } from "./oldServers.ts";

type M = Exclude<MessageInitShape<typeof MoveSchema>, { $typeName: unknown }>;
const at = timestampFromDate(new Date("2027-01-05T10:00:00Z"));
const a = (m?: M) => ({ move: m && create(MoveSchema, { oldServerId: "s1", ...m }) });
const where = (m?: M) => whereWords(a(m) as Parameters<typeof whereWords>[0]);

describe("where an account is on its way", () => {
  it("has a group for each place, and counts them", () => {
    expect(groupOf({})).toBe("there");
    // One that was given up can come again.
    expect(groupOf(a({ state: MoveState.GIVEN_UP }))).toBe("there");
    expect(
      countGroups([
        {},
        a({ stand: MoveStand.COMING }),
        a({ stand: MoveStand.SWITCHING }),
        a({ stand: MoveStand.READY }),
        a({ stand: MoveStand.NEEDS_SOMEBODY }),
      ]),
    ).toEqual({ there: 1, way: 2, ready: 1, need: 1, here: 0, live: 0 });
  });

  it("says what somebody has to look at", () => {
    const needs = { stand: MoveStand.NEEDS_SOMEBODY };
    expect(where({ ...needs, state: MoveState.LOOKED })).toBe("Something has to be decided");
    expect(where({ ...needs, state: MoveState.UNUSABLE })).toBe("It cannot be taken");
    expect(where({ ...needs, state: MoveState.FAILED })).toBe("It broke off");
    const broke = { job: SwitchJob.SWITCH, state: SwitchState.FAILED };
    expect(where({ ...needs, state: MoveState.MOVED, switch: broke })).toBe(
      "Its switch did not work",
    );
    expect(where({ ...needs, state: MoveState.LIVE, switch: { ...broke, here: true } })).toBe(
      "Not all of its switch worked",
    );
    expect(where({ ...needs, state: MoveState.MOVED })).toBe("Something is worse here");
  });

  it("says how far the others are", () => {
    expect(where()).toBe("Not here yet");
    expect(where({ stand: MoveStand.COMING, state: MoveState.WAITING })).toBe("In the queue");
    expect(
      where({
        stand: MoveStand.COMING,
        state: MoveState.MOVING,
        at: "mail",
        bytesRead: 1n << 30n,
      }),
    ).toBe("Its mail is being fetched, 1.0 GiB so far");
    expect(where({ stand: MoveStand.HERE, state: MoveState.MOVED })).toBe("Here");
    expect(where({ stand: MoveStand.HERE, comparison: { state: ComparisonState.COMPARING } })).toBe(
      "Here, and is being compared",
    );
    expect(where({ stand: MoveStand.READY })).toBe("Ready to switch over");
    expect(where({ stand: MoveStand.READY, comparison: { word: ComparisonWord.DIFFERENT } })).toBe(
      "Ready, and some of it looks different",
    );
    expect(where({ stand: MoveStand.READY, again: true })).toBe("Gets what has changed");
    const waits = { job: SwitchJob.SWITCH, state: SwitchState.WAITING };
    expect(where({ stand: MoveStand.SWITCHING, switch: waits })).toBe("Waits for its switch");
    expect(where({ stand: MoveStand.SWITCHING, switch: { ...waits, notBefore: at } })).toMatch(
      /^Switched over on Jan 5, 2027/,
    );
    expect(where({ stand: MoveStand.LIVE, liveAt: at })).toMatch(/^Live since Jan 5, 2027/);
  });

  it("sums up a server", () => {
    const s = (stands: { stand: MoveStand; accounts: number }[], accounts = 12) =>
      countWords(create(OldServerSchema, { accounts, stands }));
    expect(s([], 1)).toBe("1 account");
    expect(
      s([
        { stand: MoveStand.NEEDS_SOMEBODY, accounts: 1 },
        { stand: MoveStand.HERE, accounts: 2 },
        { stand: MoveStand.READY, accounts: 3 },
        { stand: MoveStand.LIVE, accounts: 4 },
      ]),
    ).toBe("12 accounts: 4 live, 5 here, 1 needs you");
  });
});

describe("the way of one account", () => {
  const steps = (m: M, compared = "") =>
    itsWay(create(MoveSchema, m), compared).map((s) => `${s.id} ${s.state}`);

  it("has five steps from a server that runs, and four from an archive", () => {
    const running = { oldServerId: "s1" };
    expect(steps({ ...running, state: MoveState.LOOKED })).toEqual([
      "looked done",
      "chosen next",
      "here later",
      "compared later",
      "live later",
    ]);
    const moved = { ...running, state: MoveState.MOVED, projectId: "p1" };
    expect(steps(moved)).toEqual([
      "looked done",
      "chosen done",
      "here done",
      "compared next",
      "live later",
    ]);
    expect(steps(moved, "All 4 pages are the same").at(-1)).toBe("live next");
    expect(steps({ state: MoveState.MOVED, projectId: "p1" })).toEqual([
      "looked done",
      "chosen done",
      "here done",
      "live next",
    ]);
  });

  it("has nothing next once it is live, also if nobody compared it", () => {
    expect(steps({ oldServerId: "s1", state: MoveState.LIVE, projectId: "p1" })).toEqual([
      "looked done",
      "chosen done",
      "here done",
      "compared later",
      "live done",
    ]);
  });
});

describe("what a comparison says", () => {
  const got = (words: ComparisonWord[], boxes: [bigint, bigint][] = []) =>
    create(GetMoveResponseSchema, {
      move: { comparison: { word: ComparisonWord.WORSE } },
      comparedSites: [
        { host: "a.example", pages: words.map((word, i) => ({ path: `/${i}`, word })) },
      ],
      comparedMailboxes: boxes.map(([messages, oldMessages]) => ({ messages, oldMessages })),
    });
  const { SAME, WORSE, DIFFERENT } = ComparisonWord;

  it("counts pages, and names mail if the pages are fine", () => {
    expect(comparedWords(got([SAME, WORSE, DIFFERENT]))).toBe("1 of 3 pages are the same");
    expect(comparedWords(got([SAME, SAME]))).toBe("All 2 pages are the same");
    expect(comparedWords(got([]))).toBe("Worse here");
    expect(comparedWords(create(GetMoveResponseSchema, { move: {} }))).toBe("");
    expect(worseWords(got([SAME, WORSE]))).toBe("One of 2 pages is worse here");
    expect(worseWords(got([SAME], [[1n, 2n]]))).toBe("Not all of its mail is here");
    expect(worseWords(got([SAME]))).toBe("Something is worse here");
  });
});
