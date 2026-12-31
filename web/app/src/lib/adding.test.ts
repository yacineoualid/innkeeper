// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  AskSiteResponseSchema,
  DomainSchema,
  InstallationState,
  LimitKind,
  LookAtNameResponseSchema,
  ProjectLimitSchema,
  SiteKind,
  SiteSchema,
  SiteState,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  addressFor,
  basesOf,
  cleanDomain,
  fullText,
  makingOf,
  saysOfAddress,
  siteNameFor,
  siteRoom,
  titleFor,
  userFor,
  wantsWww,
} from "./adding.ts";

const domain = (name: string, more = {}) => create(DomainSchema, { name, primary: true, ...more });

describe("where a site can be", () => {
  it("takes the domains that are here, and those of other sites", () => {
    expect(
      basesOf(
        [{ name: "annas-tulips.example" }],
        [
          { domains: [domain("shop.annas-tulips.example"), domain("tulip-fair.example")] },
          { domains: [domain("www.olive.co.uk"), domain("blog.elsewhere.example")] },
          { domains: [domain("old.example", { redirectTo: "new.example" })] },
        ],
      ),
    ).toEqual(["annas-tulips.example", "tulip-fair.example", "olive.co.uk"]);
  });

  it("makes an address of what somebody entered", () => {
    expect(addressFor("own", " Events ", "annas.example", "")).toBe("events.annas.example");
    expect(addressFor("own", "", "annas.example", "")).toBe("annas.example");
    expect(addressFor("own", "x", "", "")).toBe("");
    expect(addressFor("theirs", "x", "annas.example", "https://Tulip-Fair.example/shop?a=1")).toBe(
      "tulip-fair.example",
    );
    expect(addressFor("later", "x", "annas.example", "a.example")).toBe("");
    expect(cleanDomain("  example.com. ")).toBe("example.com");
    expect(["example.com", "example.co.uk", "a.example.com"].map(wantsWww)).toEqual([
      true,
      true,
      false,
    ]);
  });

  it("finds a name for the site, and one for people", () => {
    const name = (address: string, taken: string[] = [], wish = "wordpress") =>
      siteNameFor(address, wish as "wordpress", taken);
    expect(name("events.annas.example")).toBe("events");
    expect(name("events.annas.example", ["events", "events-2"])).toBe("events-3");
    expect(name("www.tulip-fair.example")).toBe("tulip-fair");
    expect(name("4you.example")).toBe("site-4you");
    expect(name("ab.example")).toBe("ab-site");
    expect(name("xn--mller-kva.example")).toBe("site");
    expect(name("", [], "shop")).toBe("shop");
    expect(name("", ["ghost"], "app:ghost")).toBe("ghost-2");
    const long = name(`${"a".repeat(40)}.example`, ["a".repeat(32)]);
    expect(long).toBe(`${"a".repeat(30)}-2`);
    expect(titleFor("tulip-fair.example")).toBe("Tulip Fair");
    expect(titleFor("")).toBe("My site");
    expect(userFor({ email: "anna.berg@example.com", name: "Anna" })).toBe("anna.berg");
    expect(userFor({ email: "admin@example.com", name: "Bert Moor" })).toBe("bert.moor");
    expect(userFor({ email: "me@example.com", name: "" })).toBe("owner");
  });
});

describe("what would become of a name", () => {
  const says = (look: object, label = "events") =>
    saysOfAddress(
      "own",
      label,
      "annas.example",
      create(LookAtNameResponseSchema, { domain: "events.annas.example", ...look }),
    );

  it("says it in a sentence", () => {
    expect(says({ leadsHere: true })).toEqual({
      tone: "ok",
      text: "events.annas.example is free.",
    });
    expect(says({ zone: "annas.example" })?.text).toContain("once annas.example leads here");
    expect(says({ addresses: ["198.51.100.7"] })?.text).toMatch(/^It leads to another place today/);
    expect(says({})?.text).toMatch(/^It leads nowhere yet/);
    expect(says({ leadsHere: true, toShow: true })).toMatchObject({ tone: "so" });
    expect(says({ problem: "that is taken" })).toEqual({
      tone: "wrong",
      stop: true,
      text: "That is taken.",
    });
    expect(says({ site: "events", problem: "x" })?.text).toBe(
      "events.annas.example is that of your events. Take another name.",
    );
    expect(says({ domain: "annas.example", site: "shop", problem: "x" }, "")).toEqual({
      tone: "so",
      stop: true,
      text: "annas.example itself has your shop already. Give this one a name.",
    });
    expect(saysOfAddress("own", "a", "b.example", undefined)).toBeUndefined();
    expect(saysOfAddress("later", "", "", undefined)?.tone).toBe("so");
  });
});

describe("the room of a plan", () => {
  it("is full when all sites are there", () => {
    const limit = (most: bigint | undefined, used: bigint) => [
      create(ProjectLimitSchema, { kind: LimitKind.SITES, most, used }),
    ];
    expect(siteRoom(limit(5n, 2n))).toEqual({ most: 5, used: 2, full: false });
    expect(siteRoom(limit(5n, 5n))?.full).toBe(true);
    expect(siteRoom(limit(undefined, 5n))).toBeUndefined();
    expect(siteRoom(undefined)).toBeUndefined();
    expect(fullText({ most: 5, used: 5 })).toBe(
      "Your plan has room for five sites, and all five are there.",
    );
    expect(fullText({ most: 2, used: 2 })).toContain("both");
    expect(fullText({ most: 1, used: 1 })).toContain("one site, and that is there");
    expect(fullText({ most: 1, used: 3 })).toContain("one site");
    expect(fullText({ most: 0, used: 0 })).toBe("Your plan has no room for websites.");
    expect(fullText({ most: 2, used: 12 })).toContain("12 are there");
  });
});

describe("how far a new site is", () => {
  const site = (more: object = {}) =>
    create(SiteSchema, {
      name: "events",
      kind: SiteKind.PHP,
      state: SiteState.READY,
      locked: false,
      domains: [
        domain("events.annas.example", {
          zone: "annas.example",
          zoneUsed: true,
          zoneRecords: true,
        }),
      ],
      ...more,
    });
  const installing = (state: InstallationState, message = "") => ({
    locked: true,
    installation: { appName: "WordPress", state, message },
  });
  const asked = (more: object) => create(AskSiteResponseSchema, { leadsHere: true, ...more });
  const states = (m: ReturnType<typeof makingOf>) => m.steps.map((s) => `${s.id} ${s.state}`);

  it("goes from step to step as the server says so", () => {
    const first = makingOf(
      site({ state: SiteState.WAITING, ...installing(InstallationState.WAITING) }),
      undefined,
    );
    expect(states(first)).toEqual([
      "place now",
      "address later",
      "app later",
      "certificate later",
      "open later",
    ]);
    expect(first.light).toBe(0);
    const middle = makingOf(
      site(installing(InstallationState.RUNNING, "Setting up WordPress.\nmore")),
      asked({ reached: false }),
    );
    expect(states(middle)).toEqual([
      "place done",
      "address done",
      "app now",
      "certificate later",
      "open later",
    ]);
    expect(middle.steps[2]?.note).toBe("Setting up WordPress.");
    expect(middle.up).toBe(false);
    expect(middle.light).toBeGreaterThan(0);
    // A certificate can be there before the app is.
    expect(
      states(makingOf(site(installing(InstallationState.RUNNING)), asked({ reached: true }))),
    ).toEqual(["place done", "address done", "app now", "certificate done", "open later"]);
    const end = makingOf(site(), asked({ reached: true }));
    expect(states(end)).toEqual(["place done", "address done", "certificate done", "open done"]);
    expect(end).toMatchObject({ up: true, light: 1, leads: false, failed: false });
  });

  it("waits for somebody only where the domain is elsewhere", () => {
    const away = { domains: [domain("tulip-fair.example")] };
    const m = makingOf(site(away), asked({ leadsHere: false, addresses: ["198.51.100.7"] }));
    expect(m.leads).toBe(true);
    expect(states(m)).toEqual(["place done", "address waits", "certificate later", "open later"]);
    // Its DNS is here: the record is on its way. Unless it has one of its own, or nobody uses it yet.
    expect(makingOf(site(), asked({ leadsHere: false })).leads).toBe(false);
    for (const more of [
      { zoneUsed: true, zoneRecords: false },
      { zoneUsed: false, zoneRecords: true },
    ]) {
      const here = {
        domains: [domain("events.annas.example", { zone: "annas.example", ...more })],
      };
      expect(makingOf(site(here), asked({ leadsHere: false })).leads).toBe(true);
    }
    // Not asked yet: nobody has to be troubled.
    expect(makingOf(site(away), undefined).leads).toBe(false);
    // The certificate was there before, such as for a site that was brought here.
    const has = {
      domains: [domain("a.example", { certificateNotAfter: timestampFromDate(new Date()) })],
    };
    expect(makingOf(site(has), undefined).up).toBe(true);
  });

  it("says that it failed, and closes nothing", () => {
    const m = makingOf(
      site(installing(InstallationState.FAILED, "No room.")),
      asked({ reached: true }),
    );
    expect(m).toMatchObject({ failed: true, up: false });
    expect(m.steps.some((s) => s.state === "now")).toBe(false);
  });

  it("takes an app in a container until it runs, and one without an address as it is", () => {
    const app = { kind: SiteKind.APP, locked: true };
    const m = makingOf(site(app), asked({ reached: true }), { name: "Ghost", running: false });
    expect(states(m)).toContain("app now");
    expect(
      makingOf(site(app), asked({ reached: true }), { name: "Ghost", running: true }).steps.at(-1),
    ).toMatchObject({ id: "open", state: "now" });
    expect(states(makingOf(site({ domains: [] }), undefined))).toEqual(["place done"]);
    expect(
      states(
        makingOf(site({ domains: [], previewDomain: "a.sslip.io" }), asked({ reached: true })),
      ),
    ).toHaveLength(4);
  });
});
