// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { TicketSchema, TicketState } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { deskState, howManyWait, nextOf, waitsFor, whoOf } from "./tickets.ts";

const now = new Date(2026, 11, 30, 9, 11);
const ago = (minutes: number) => timestampFromDate(new Date(now.getTime() - minutes * 60_000));
const ticket = (more: MessageInitShape<typeof TicketSchema> = {}) =>
  create(TicketSchema, { id: "t", state: TicketState.OPEN, ...more });

describe("how long somebody waits", () => {
  it.each([
    [0, "1 min"],
    [24, "24 min"],
    [59, "59 min"],
    [70, "1 hour"],
    [47 * 60, "47 hours"],
    [72 * 60, "3 days"],
  ])("%i minutes", (minutes, text) => {
    expect(waitsFor(ago(minutes), now)).toBe(text);
  });
});

describe("how many wait", () => {
  const at = (...minutes: number[]) => minutes.map((m) => ticket({ since: ago(m) }));
  it("says since when the first one does, whichever stands on top", () => {
    expect(howManyWait(3, at(6, 24, 11), now)).toMatch(
      /^Three wait for you, the first since 0?8:47( AM)?\.$/,
    );
    expect(howManyWait(1, at(60 * 20), now)).toBe("One waits for you, since yesterday.");
    expect(howManyWait(2, at(60 * 24 * 7, 5), now)).toBe(
      "Two wait for you, the first since December 23.",
    );
  });

  it("does not guess if not all of them are known", () => {
    expect(howManyWait(130, at(6, 24), now)).toBe("130 wait for you.");
    expect(howManyWait(2, undefined, now)).toBe("Two wait for you.");
    expect(howManyWait(0, [], now)).toBe("Nobody waits for you.");
  });
});

describe("the next one", () => {
  const all = [
    ticket({ id: "a" }),
    ticket({ id: "b", takenById: "mia" }),
    ticket({ id: "c", resellerId: "r" }),
    ticket({ id: "d", state: TicketState.ANSWERED }),
    ticket({ id: "e", takenById: "me" }),
    ticket({ id: "f" }),
  ];
  it("is the first that waits, and that nobody else looks after", () => {
    const of = (id: string, myId = "me", resellerId = "") =>
      nextOf(all, id, { myId, resellerId })?.id;
    expect(of("a")).toBe("e");
    expect(of("x")).toBe("a");
    expect(of("a", "ben")).toBe("f");
    expect(of("a", "rosa", "r")).toBe("c");
    expect(of("c", "rosa", "r")).toBeUndefined();
  });
});

it("says for whom it waits, and whose it is", () => {
  expect(deskState(ticket(), true)).toEqual({ label: "Waits for you", tone: "lamp" });
  expect(deskState(ticket({ resellerId: "r" }), true).label).toBe("Waits for the reseller");
  expect(deskState(ticket({ resellerId: "r" }), false).label).toBe("Waits for you");
  expect(whoOf(ticket({ askedBy: "Anna", customerName: "Tulips" }))).toBe("Anna of Tulips");
  expect(whoOf(ticket({ customerName: "Tulips" }))).toBe("Tulips");
  expect(whoOf(ticket({ sender: "x@y.example" }))).toBe("x@y.example");
  expect(whoOf(ticket())).toBe("Nobody knows who");
});
