// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { FoundKind, FoundSchema, FoundState } from "@innkeeper/api";
import { beforeEach, describe, expect, it } from "vitest";
import { foundEntries } from "./finds.ts";
import { forgetOpened } from "./forget.ts";
import { keepOpened, openedLately } from "./opened.ts";

const now = new Date(2026, 11, 31, 9, 30);
const at = (h: number, m: number) => timestampFromDate(new Date(2026, 11, 31, h, m));
const entries = (f: MessageInitShape<typeof FoundSchema>, host = true, guards = false) =>
  foundEntries([create(FoundSchema, f)], { host, guards, now });
const said = (f: MessageInitShape<typeof FoundSchema>, host = true) => {
  const [e] = entries(f, host);
  return [e?.label, e?.hint, e?.to];
};

const tulips = { customerId: "c1", customer: "Annas Tulips" };
const shop = { kind: FoundKind.SITE, id: "s1", name: "shop", projectId: "p1" };

describe("what the server found", () => {
  it("says whose it is and how it is, and where it leads", () => {
    expect(
      said({ kind: FoundKind.CUSTOMER, id: "c1", name: "Annas Tulips", count: 2, plan: "Medium" }),
    ).toEqual(["Annas Tulips", "customer, 2 sites, Medium", "/console/customers/c1"]);
    expect(
      said({ kind: FoundKind.PERSON, id: "u1", name: "Anna", detail: "a@x.example", ...tulips }),
    ).toEqual(["Anna", "person of Annas Tulips, a@x.example", "/console/customers/c1"]);
    expect(said({ ...shop, ...tulips, state: FoundState.DOWN })).toEqual([
      "shop",
      "site of Annas Tulips, does not work",
      "/panel/projects/p1/sites/shop",
    ]);
    expect(said({ ...shop, detail: "tulips.example", state: FoundState.UP }, false)).toEqual([
      "shop",
      "tulips.example, up",
      "/panel/projects/p1/sites/shop",
    ]);
    expect(
      said({
        kind: FoundKind.TICKET,
        id: "t1",
        name: "It is slow",
        state: FoundState.WAITS,
        at: at(8, 2),
        ...tulips,
      }),
    ).toEqual([
      "“It is slow”",
      expect.stringMatching(/^ticket of Annas Tulips, waits since 0?8:02/),
      "/console/support/t1",
    ]);
    const bill = {
      kind: FoundKind.BILL,
      id: "b1",
      name: "INV-1",
      amount: { units: 1200n, currency: "EUR", decimals: 2 },
      state: FoundState.PAID,
      at: at(1, 0),
    };
    expect(said({ ...bill, ...tulips })).toEqual([
      "Bill INV-1",
      "Annas Tulips, €12.00, paid",
      "/console/bills/c1/b1",
    ]);
    expect(said({ ...bill, customerId: "c1" }, false)).toEqual([
      "Bill INV-1",
      expect.stringMatching(/^(31 December|December 31), €12\.00, paid$/),
      "/panel/bills/c1/b1",
    ]);
    expect(
      said({
        kind: FoundKind.SERVER,
        id: "n1",
        name: "fra-2",
        state: FoundState.UP,
        fullAt: timestampFromDate(new Date(2027, 0, 9)),
      }),
    ).toEqual(["fra-2", "server, its disk is full in 9 days", "/console/servers/n1"]);
  });

  it("opens one of a list on the page that has it", () => {
    const domain = { kind: FoundKind.DOMAIN, name: "x.example", projectId: "p1" };
    expect(entries({ ...domain, id: "z1" })[0]).toMatchObject({
      to: "/panel/projects/p1/domains",
      asked: { open: "domain", which: "x.example" },
    });
    // Only its mail is here, or only its contract.
    expect(entries(domain)[0]).toMatchObject({ to: "/panel/projects/p1/email" });
    const bought = { kind: FoundKind.DOMAIN, name: "x.example", domainId: "d1", customerId: "c1" };
    expect(said(bought, false)[2]).toBe("/panel/domains/c1/d1");
    expect(said(bought)[2]).toBe("/console/sales/domains");
    expect(
      entries({ kind: FoundKind.MAILBOX, id: "m1", name: "a@x.example", projectId: "p1" })[0],
    ).toMatchObject({ asked: { open: "mail", which: "a@x.example", show: "a@x.example" } });
  });

  it("lets those who look after servers do something about an address", () => {
    const out = {
      kind: FoundKind.ADDRESS,
      name: "192.0.2.1",
      state: FoundState.SHUT_OUT,
      at: at(8, 51),
      count: 14,
    };
    const all = entries(out, true, true);
    expect(all.map((e) => e.label)).toEqual([
      "192.0.2.1",
      "Let 192.0.2.1 in again",
      "Never shut out 192.0.2.1",
    ]);
    expect(all[0]?.hint).toMatch(/^shut out by Guard since 0?8:51.*, after 14 wrong passwords$/);
    expect(all[2]?.asked).toMatchObject({ open: "never", fill: "192.0.2.1" });
    expect(entries(out)).toHaveLength(1);
    expect(
      entries({ ...out, state: FoundState.NOT_SHUT_OUT }, true, true).map((e) => e.label),
    ).toEqual(["192.0.2.1", "Never shut out 192.0.2.1"]);
  });
});

describe("what was opened lately", () => {
  beforeEach(forgetOpened);
  const one = (name: string) => {
    const [e] = entries({ ...shop, id: name, name, ...tulips, state: FoundState.UP });
    if (!e) throw new Error("nothing");
    return e;
  };

  it("is there again, the last three, without how it was then", () => {
    for (const n of ["a", "b", "c", "d", "b"]) keepOpened("anna", "", one(n));
    const list = openedLately("anna", "");
    expect(list.map((e) => e.label)).toEqual(["b", "d", "c"]);
    expect(list[0]).toMatchObject({
      hint: "site of Annas Tulips",
      into: { kind: "site", id: "b" },
    });
  });

  it("is for one person and one side alone, and for two weeks", () => {
    keepOpened("anna", "", one("a"), Date.now() - 15 * 86_400_000);
    keepOpened("anna", "agency", one("b"));
    expect(openedLately("anna", "")).toEqual([]);
    expect(openedLately("anna", "agency")).toHaveLength(1);
    expect(openedLately("bert", "agency")).toEqual([]);
    // Whoever is there next takes the place, and nothing of the other stays.
    keepOpened("bert", "", one("c"));
    expect(openedLately("anna", "agency")).toEqual([]);
    forgetOpened();
    expect(localStorage.length).toBe(0);
  });

  it("has things, and no pages", () => {
    keepOpened("anna", "", { ...one("a"), id: "page /console" });
    expect(openedLately("anna", "")).toEqual([]);
    localStorage.setItem("innkeeper.opened", "{not json");
    expect(openedLately("anna", "")).toEqual([]);
  });
});
