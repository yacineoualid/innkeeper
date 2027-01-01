// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  DomainRenewal,
  type DomainSchema,
  ListMailResponseSchema,
  OwnDomainSchema,
  OwnDomainState,
  SiteSchema,
  ZoneSchema,
  ZoneUse,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  type DomainRow,
  domainRows,
  elsewhereOf,
  projectOf,
  untilWhen,
  waitsForThem,
  whereItLeads,
} from "./domainList.ts";

const day = timestampFromDate(new Date("2027-03-14T00:00:00Z"));
const zone = (name: string, use = ZoneUse.USED) => create(ZoneSchema, { id: name, name, use });
const own = (name: string, more: MessageInitShape<typeof OwnDomainSchema> = {}) =>
  create(OwnDomainSchema, {
    id: name,
    name,
    state: OwnDomainState.THERE,
    endsAt: day,
    renewal: DomainRenewal.RENEWS,
    ...more,
  });
const site = (name: string, ...domains: MessageInitShape<typeof DomainSchema>[]) =>
  create(SiteSchema, { id: name, name, domains });
const short = (rows: DomainRow[]) =>
  rows.map((r) =>
    [
      r.name,
      whereItLeads(r).label,
      r.sites.join("+"),
      r.onTo && `on to ${r.onTo}`,
      r.mail && `${r.mailboxes} mailboxes`,
      r.waits && `${r.waits} waits`,
      untilWhen(r, true).replace(/\d+ March 2027|March \d+, 2027/, "DAY"),
    ]
      .filter(Boolean)
      .join(" | "),
  );

describe("the domains of a project", () => {
  it("are one each, with their DNS, their contract, and what uses them", () => {
    const there = { certificateNotAfter: day, zoneUsed: true };
    const rows = domainRows({
      projectId: "p1",
      zones: [zone("tulips.example"), zone("fair.example", ZoneUse.NOT_YET), zone("alt.example")],
      own: [
        own("tulips.example", { leads: { projectId: "p1" } }),
        own("alt.example", { leads: { projectId: "p1" }, renewal: DomainRenewal.ENDS }),
        own("spare.example", { leads: { nameServers: ["ns1.far.example"] } }),
        own("other.example", { leads: { projectId: "p2" } }),
        own("gone.example", { state: OwnDomainState.GONE }),
      ],
      sites: [
        site(
          "shop",
          { name: "tulips.example", primary: true, ...there },
          { name: "www.tulips.example", redirectTo: "tulips.example", ...there },
          { name: "alt.example", redirectTo: "tulips.example", ...there },
        ),
        site("journal", { name: "journal.tulips.example", primary: true, ...there }),
        site("fair", { name: "fair.example", primary: true, zone: "fair.example" }),
        site("old", { name: "www.far.example", primary: true }),
      ],
      mail: create(ListMailResponseSchema, {
        domains: [
          { id: "m1", name: "tulips.example" },
          { id: "m2", name: "letters.example" },
        ],
        mailboxes: [{ domainId: "m1" }, { domainId: "m1" }],
      }),
    });
    expect(short(rows)).toEqual([
      "alt.example | Leads here | on to tulips.example | Yours until DAY. It is not renewed.",
      "fair.example | Leads elsewhere | fair | fair waits | Registered with another company.",
      "far.example | Leads elsewhere | old | old waits | Registered with another company.",
      "letters.example | Leads elsewhere | 0 mailboxes | Registered with another company.",
      "spare.example | Leads elsewhere | Yours until DAY. It renews by itself.",
      "tulips.example | Leads here | shop+journal | 2 mailboxes | Yours until DAY. It renews by itself.",
    ]);
    // Only one is waited for, and only where somebody has to do something at another company.
    expect(rows.filter(waitsForThem).map((r) => r.name)).toEqual(["fair.example"]);
  });

  it("does not say more than somebody may know", () => {
    const [row] = domainRows({ projectId: "p1", zones: [zone("tulips.example")] });
    expect(row && untilWhen(row, false)).toBe("");
    const projects = [
      { id: "p1", customerId: "c1" },
      { id: "p2", customerId: "c1" },
      { id: "p3", customerId: "c2" },
    ];
    const at = (more: MessageInitShape<typeof OwnDomainSchema>) =>
      projectOf(own("a", more), "c1", projects);
    expect(at({ leads: { projectId: "p2" } })).toBe("p2");
    expect(at({ leads: { nameServers: ["ns1.far.example"] } })).toBe("p1");
    expect(at({ leads: { projectId: "p3" } })).toBeUndefined();
    expect(at({ state: OwnDomainState.LEFT })).toBeUndefined();
    expect(projectOf(own("a"), "c9", projects)).toBeUndefined();
    expect(elsewhereOf([own("a", { leads: { projectId: "p2" } }), own("b")], "p1")).toBe(1);
  });
});
