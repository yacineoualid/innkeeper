// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { CustomerGlanceSchema, CustomerSchema, MoneySchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  addUp,
  hasWhat,
  isNew,
  isOne,
  pressing,
  projectNameFor,
  type Row,
  rowsOf,
  sinceWhen,
  sorted,
  together,
  whoDecides,
} from "./customers.ts";

const now = new Date(2026, 11, 30, 9, 0);
const ago = (days: number) => timestampFromDate(new Date(2026, 11, 30 - days, 8, 0));
const euro = (units: number, currency = "EUR") =>
  create(MoneySchema, { units: BigInt(units), currency, decimals: 2 });
const glance = (more: MessageInitShape<typeof CustomerGlanceSchema>) =>
  create(CustomerGlanceSchema, more);
const row = (
  more: MessageInitShape<typeof CustomerGlanceSchema>,
  name = "Anna",
  days = 400,
): Row => ({
  customer: create(CustomerSchema, { id: name, name, createdAt: ago(days) }),
  glance: glance(more),
});

describe("what a customer has", () => {
  it.each([
    [{ plans: ["Medium"], projects: 1 }, "Medium"],
    [{ plans: ["Medium"], projects: 1, domains: 1 }, "Medium, and a domain"],
    [{ plans: ["Large", "Small"], projects: 3, domains: 2 }, "Large and Small, and two domains"],
    [{ projects: 1 }, "A project without a plan"],
    [{ projects: 2, domains: 1 }, "Two projects without a plan, and a domain"],
    [{ domains: 1 }, "A domain"],
    [{}, "Nothing yet"],
  ])("is said in a few words: %o", (g, text) => {
    expect(hasWhat(glance(g))).toBe(text);
  });

  it("is not guessed as long as it is not known", () => {
    expect(hasWhat(undefined)).toBe("");
  });
});

describe("what is most pressing", () => {
  const label = (more: MessageInitShape<typeof CustomerGlanceSchema>, days = 400) => {
    const p = pressing(row(more, "Anna", days), now);
    return p && [p.label, p.tone];
  };

  it("is lit only where it waits for whoever looks", () => {
    expect(label({ down: 1, waiting: 2, owed: [euro(1200)], lateSince: ago(6) })).toEqual([
      "A site does not work",
      "lamp",
    ]);
    expect(label({ down: 2 })).toEqual(["Two sites do not work", "lamp"]);
    expect(label({ waiting: 1, suspended: 1, projects: 1 })).toEqual([
      "Waits for an answer",
      "lamp",
    ]);
    expect(label({ projects: 1, suspended: 1 })).toEqual(["Stands still", "danger"]);
    expect(label({ projects: 2, suspended: 1 })).toEqual(["A project stands still", "danger"]);
    expect(label({ owed: [euro(1200)], lateSince: ago(6) })).toEqual([
      "€12.00, 6 days late",
      "danger",
    ]);
    expect(label({ owed: [euro(1200)], lateSince: ago(1) })).toEqual([
      "€12.00, a day late",
      "danger",
    ]);
  });

  it("is nothing with a bill that is not late, and with whom all is well", () => {
    expect(label({ owed: [euro(1200)] })).toBeUndefined();
    expect(label({ projects: 1, sites: 3 })).toBeUndefined();
    expect(label({}, 3)).toEqual(["New", "neutral"]);
  });
});

describe("the list", () => {
  const rows = [
    row({ sites: 1, monthly: [euro(2400)] }, "Cafe", 10),
    row({ sites: 9, monthly: [euro(600)], owed: [euro(5)], lateSince: ago(3) }, "Anna", 400),
    row({ sites: 3, down: 1 }, "Bikes", 90),
  ];
  const names = (by: Parameters<typeof sorted>[1], turned?: boolean) =>
    sorted(rows, by, turned).map((r) => r.customer.name);

  it("puts those who need somebody first, and sorts as one wants", () => {
    expect(names("pressing")).toEqual(["Bikes", "Anna", "Cafe"]);
    expect(names("name")).toEqual(["Anna", "Bikes", "Cafe"]);
    expect(names("pays")).toEqual(["Cafe", "Anna", "Bikes"]);
    expect(names("sites")).toEqual(["Anna", "Bikes", "Cafe"]);
    expect(names("since")).toEqual(["Cafe", "Bikes", "Anna"]);
    expect(names("since", true)).toEqual(["Anna", "Bikes", "Cafe"]);
  });

  it("can have only some of them", () => {
    const of = (which: Parameters<typeof isOne>[1]) =>
      rows.filter((r) => isOne(r, which, now)).map((r) => r.customer.name);
    expect(of("new")).toEqual(["Cafe"]);
    expect(of("owe")).toEqual(["Anna"]);
    expect(of("still")).toEqual([]);
    expect(of("all")).toHaveLength(3);
  });

  it("finds for each what is known of it", () => {
    const customers = ["a", "b"].map((id) => create(CustomerSchema, { id, name: id }));
    const got = rowsOf(customers, [glance({ customerId: "b", sites: 2 })]);
    expect(got.map((r) => r.glance?.sites)).toEqual([undefined, 2]);
  });
});

describe("words", () => {
  it("say who is new for as long as the host looks closer, or for a month", () => {
    const of = (more: MessageInitShape<typeof CustomerSchema>) =>
      isNew(create(CustomerSchema, more), now);
    expect(of({ createdAt: ago(29) })).toBe(true);
    expect(of({ createdAt: ago(31) })).toBe(false);
    expect(of({ createdAt: ago(31), newUntil: ago(-4) })).toBe(true);
    expect(of({})).toBe(false);
  });

  it("say since when, to the day for who is new", () => {
    expect(sinceWhen(ago(0), now)).toBe("Today");
    expect(sinceWhen(ago(1), now)).toBe("Yesterday");
    expect(sinceWhen(ago(20), now)).toBe("December 10");
    expect(sinceWhen(ago(300), now)).toBe("March 2026");
    expect(sinceWhen(undefined, now)).toBe("");
  });

  it("add up each currency for itself", () => {
    const all = addUp([[euro(100)], [euro(250), euro(7, "CHF")], []]);
    expect(all.map((m) => [m.currency, m.units])).toEqual([
      ["EUR", 350n],
      ["CHF", 7n],
    ]);
    expect(together(214, [euro(648000)])).toBe("214. Together, they pay €6,480.00 a month.");
    expect(together(3, [])).toBe("Three.");
    expect(together(0, [])).toBe("");
  });

  it("say who decides there", () => {
    expect(whoDecides({ owners: ["Anna"] })).toBe("Anna decides there.");
    expect(whoDecides({ owners: ["Anna", "Mia", "Tom"] })).toBe("Anna, Mia and Tom decide there.");
    expect(whoDecides({ owners: [] })).toBe("Nobody has accepted the invitation yet.");
  });

  it.each([
    ["Annas Bakery", "annasbakery"],
    ["Café Straße", "cafestrasse"],
    ["3 Brothers & Sons", "brotherssons"],
    ["A very long name of a company", "averylongnameofa"],
    ["Ü", ""],
    ["北京", ""],
  ])("make a project's name out of %s", (name, want) => {
    expect(projectNameFor(name)).toBe(want);
  });
});
