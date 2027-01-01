// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  DomainFree,
  FoundDomainsSchema,
  LimitKind,
  ListMailResponseSchema,
  MailRecordPurpose,
  MailRecordSchema,
  MailRecordState,
  ProjectLimitSchema,
  SiteSchema,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  domainFound,
  fullOf,
  handOnMailbox,
  mailboxForm,
  mailPageThere,
  mailPlaces,
  phonePage,
  readDatabaseName,
  readDomain,
  readMailbox,
  roomFor,
  whereMailGoes,
} from "./windows.ts";

describe("the domains for a mailbox", () => {
  const mail = create(ListMailResponseSchema, { domains: [{ id: "d1", name: "tulips.example" }] });
  const site = (...names: string[]) =>
    create(SiteSchema, { domains: names.map((name) => ({ name })) });

  it("begin with those that have mail", () => {
    expect(
      mailPlaces(
        mail,
        ["fair.example", "tulips.example"],
        [
          site("shop.tulips.example", "www.tulips.example"),
          site("www.bikes.example", "*.bikes.example"),
          site("news.fair.example"),
        ],
      ),
    ).toEqual([
      { name: "tulips.example", id: "d1" },
      { name: "fair.example" },
      { name: "bikes.example" },
    ]);
    expect(mailPlaces(undefined, [], [])).toEqual([]);
  });
});

describe("what somebody types", () => {
  it("is read as a mailbox, with its domain if it has one", () => {
    expect(readMailbox(" Lea ")).toEqual({ name: "lea" });
    expect(readMailbox("Lea Meyer")).toEqual({ name: "lea.meyer" });
    expect(readMailbox("Lea@Tulips.example")).toEqual({ name: "lea", domain: "tulips.example" });
    expect(readMailbox("lea@")).toEqual({ name: "lea" });
    for (const good of ["lea", "lea.meyer", "o'brien", "a_b-c"]) expect(good).toMatch(mailboxForm);
    for (const bad of ["", ".lea", "lea.", "léa", "a b"]) expect(bad).not.toMatch(mailboxForm);
  });

  it("is read as the name of a database", () => {
    expect(readDatabaseName("Newsletter 2027!")).toBe("newsletter_2027_");
    expect(readDatabaseName("2027 letters")).toBe("letters");
    expect(readDatabaseName("a".repeat(40))).toHaveLength(32);
  });

  it("is read as a domain", () => {
    expect(readDomain(" https://www.Tulips.example/shop?x ")).toBe("tulips.example");
    expect(readDomain("tulips.example.")).toBe("tulips.example");
    expect(readDomain("tulips")).toBe("tulips");
  });
});

describe("the room of a plan", () => {
  const limit = (most: bigint | undefined, used: bigint) => [
    create(ProjectLimitSchema, { kind: LimitKind.SITES, most, used }),
  ];

  it("is full when all of them are there", () => {
    expect(roomFor(limit(5n, 2n), LimitKind.SITES)).toEqual({ most: 5, used: 2, full: false });
    expect(roomFor(limit(5n, 5n), LimitKind.SITES)?.full).toBe(true);
    expect(roomFor(limit(5n, 5n), LimitKind.MAILBOXES)).toBeUndefined();
    expect(roomFor(limit(undefined, 5n), LimitKind.SITES)).toBeUndefined();
    expect(roomFor(undefined, LimitKind.SITES)).toBeUndefined();
  });

  it("is said in words", () => {
    const says = (most: number, used: number, kind = LimitKind.SITES) =>
      fullOf(kind, { most, used });
    expect(says(5, 5)).toBe("Your plan has room for five sites, and all five are there.");
    expect(says(2, 2)).toBe("Your plan has room for two sites, and both are there.");
    expect(says(1, 1)).toBe("Your plan has room for one site, and that is there.");
    expect(says(1, 3)).toBe("Your plan has room for one site, and three are there.");
    expect(says(2, 12)).toBe("Your plan has room for two sites, and 12 are there.");
    expect(says(0, 0, LimitKind.MAILBOXES)).toBe("Your plan has no room for mailboxes.");
    expect(fullOf(LimitKind.DATABASES, { most: 3, used: 3 }, "The project's plan")).toBe(
      "The project's plan has room for three databases, and all three are there.",
    );
  });
});

describe("the mail of a domain", () => {
  const mx = (about: object) => [
    create(MailRecordSchema, { purpose: MailRecordPurpose.MX, ...about }),
  ];

  it("goes here, comes by itself, or goes elsewhere", () => {
    expect(whereMailGoes(undefined)).toBeUndefined();
    expect(whereMailGoes(mx({}))).toBeUndefined();
    expect(whereMailGoes(mx({ state: MailRecordState.THERE }))).toBe("here");
    expect(whereMailGoes(mx({ state: MailRecordState.MISSING, byItself: true }))).toBe("soon");
    expect(
      whereMailGoes(
        mx({ state: MailRecordState.OTHER, byItself: true, inTheWay: ["MX 10 mail.old.example."] }),
      ),
    ).toBe("elsewhere");
    expect(
      whereMailGoes(mx({ state: MailRecordState.OTHER, found: ["10 mail.old.example."] })),
    ).toBe("elsewhere");
    expect(whereMailGoes(mx({ state: MailRecordState.MISSING }))).toBe("nowhere");
  });

  it("has its pages once others find them", () => {
    const records = [
      create(MailRecordSchema, {
        purpose: MailRecordPurpose.SETTINGS,
        state: MailRecordState.THERE,
      }),
      create(MailRecordSchema, { purpose: MailRecordPurpose.WEBMAIL }),
    ];
    expect(mailPageThere(records, MailRecordPurpose.SETTINGS)).toBe(true);
    expect(mailPageThere(records, MailRecordPurpose.WEBMAIL)).toBe(false);
    expect(mailPageThere(undefined, MailRecordPurpose.SETTINGS)).toBe(false);
  });
});

describe("what one hands on", () => {
  it("has all that a mailbox needs, and nothing that does not work", () => {
    const about = {
      address: "lea@tulips.example",
      password: "kwm4t-8rzh2",
      server: "mail.host.example",
    };
    const all = handOnMailbox({
      ...about,
      phonePage: phonePage(about.address),
      webmail: "https://webmail.tulips.example/",
    });
    expect(all).toContain("Password: kwm4t-8rzh2");
    expect(all).toContain("https://autoconfig.tulips.example/?address=lea%40tulips.example");
    expect(all).toContain("In a browser: https://webmail.tulips.example/");
    expect(all).toContain("Incoming mail (IMAP): mail.host.example, port 993, SSL/TLS");
    const some = handOnMailbox({ address: about.address, server: about.server });
    expect(some).not.toMatch(/Password:|iPhone|browser/);
  });
});

describe("a domain that somebody typed", () => {
  const found = create(FoundDomainsSchema, {
    label: "tulip-fair",
    domains: [
      { name: "tulip-fair.example", free: DomainFree.NO, canMove: true },
      { name: "tulip-fair.shop", free: DomainFree.YES },
      { name: "tulip-fair.eu", free: DomainFree.UNSPECIFIED },
      { name: "tulip-fair.com", free: DomainFree.YES },
    ],
  });

  it("is that one, with others that are free", () => {
    const { exact, others } = domainFound("tulip-fair.example", found);
    expect(exact?.canMove).toBe(true);
    expect(others.map((d) => d.name)).toEqual(["tulip-fair.shop", "tulip-fair.com"]);
    const free = domainFound("tulip-fair.shop", found);
    expect(free.exact?.free).toBe(DomainFree.YES);
    expect(free.others.map((d) => d.name)).toEqual(["tulip-fair.com"]);
  });

  it("is none of those without its ending", () => {
    expect(domainFound("tulip-fair", found).exact).toBeUndefined();
    expect(domainFound("tulip-fair.xyz", found).exact).toBeUndefined();
    expect(domainFound("tulip-fair.xyz", undefined)).toEqual({ exact: undefined, others: [] });
  });

  it("is found with the other spelling of an umlaut", () => {
    const other = create(FoundDomainsSchema, {
      label: "xn--mller-kva",
      domains: [{ name: "xn--mller-kva.example", free: DomainFree.NO }],
    });
    expect(domainFound("müller.example", other).exact?.name).toBe("xn--mller-kva.example");
  });
});
