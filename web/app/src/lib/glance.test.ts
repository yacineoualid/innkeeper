// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate, timestampNow } from "@bufbuild/protobuf/wkt";
import {
  type Backup,
  BackupDatabaseSchema,
  BackupSchema,
  BackupState,
  GetPageViewsResponseSchema,
  InstallationState,
  SiteKind,
  SiteSchema,
  SiteState,
  SiteTrafficSchema,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  addressOf,
  byTrouble,
  compareViews,
  databasesOf,
  dayHeading,
  filesOf,
  howSites,
  lastBackup,
  lately,
  nightsOf,
  runsOn,
  type SiteHow,
  type SiteStatus,
  sinceWhen,
  siteStatus,
  thatNight,
  viewBars,
  viewsOf,
  whichNight,
} from "./glance.ts";

const site = (own: MessageInitShape<typeof SiteSchema> = {}) =>
  create(SiteSchema, { id: "s1", name: "shop", state: SiteState.READY, ...own });
const traffic = (own: MessageInitShape<typeof SiteTrafficSchema>) =>
  create(SiteTrafficSchema, { watched: true, ...own });
const now = new Date(2026, 11, 30, 9, 11);
const at = (day: number, hour = 2, minute = 14) => new Date(2026, 11, day, hour, minute);
const backup = (started: Date, own: MessageInitShape<typeof BackupSchema> = {}): Backup =>
  create(BackupSchema, {
    id: String(started.getTime()),
    state: BackupState.SUCCEEDED,
    startedAt: timestampFromDate(started),
    ...own,
  });

describe("how a site is", () => {
  it("says what matters most", () => {
    const health = { checkedAt: timestampNow() };
    const how = (
      own: MessageInitShape<typeof SiteSchema>,
      t?: MessageInitShape<typeof SiteTrafficSchema>,
    ) => siteStatus(site(own), t && traffic(t)).how;
    expect(how({}, { health })).toBe("up");
    // Nobody has asked it yet.
    expect(how({}, {})).toBe("ready");
    expect(how({})).toBe("ready");
    expect(how({}, { health: { ...health, problem: "it answered 500" } })).toBe("down");
    // Nobody asks it any more: what was wrong then says nothing about now.
    expect(how({}, { watched: false, health: { ...health, problem: "it answered 500" } })).toBe(
      "ready",
    );
    expect(how({ locked: true }, { health: { ...health, problem: "it answered 500" } })).toBe(
      "closed",
    );
    expect(how({ state: SiteState.APPLYING }, { health })).toBe("starting");
    expect(how({ reason: "Suspended", state: SiteState.FAILED })).toBe("off");
    expect(how({ locked: true, installation: { state: InstallationState.RUNNING } })).toBe(
      "making",
    );
    expect(how({ installation: { state: InstallationState.FAILED } })).toBe("not_made");
    expect(how({ locked: true, state: SiteState.WAITING })).toBe("starting");
    const proof = { recordName: "_innkeeper.tulips.example", recordValue: "word" };
    expect(how({ domains: [{ name: "tulips.example", primary: true, proof }] })).toBe("waits");
    expect(how({ domains: [{ name: "www.tulips.example", proof }] })).toBe("ready");
    const broken = siteStatus(
      site({ state: SiteState.FAILED, reason: "NoSpace", message: "the disk is full" }),
    );
    expect([broken.how, broken.detail]).toEqual(["faulty", "The disk is full. (NoSpace)"]);
  });

  it("is said about all of them in one sentence", () => {
    const all = (...how: SiteHow[]) => howSites(how.map((h) => ({ how: h }) as SiteStatus));
    expect(all()).toBe("");
    expect(all("up")).toBe("Your site is up.");
    expect(all("down")).toBe("Your site does not work.");
    expect(all("up", "ready")).toBe("Both of your sites are up.");
    expect(all("closed", "closed")).toBe("Both of your sites are closed to visitors.");
    expect(all("down", "down", "down")).toBe("All of your three sites do not work.");
    expect(all("up", "up", "up", "up")).toBe("All of your four sites are up.");
    expect(all("waits")).toBe("Your site waits for you.");
    expect(all("up", "down")).toBe("One of your sites is up and one does not work.");
    expect(all("up", "up", "closed", "down")).toBe(
      "Two of your sites are up, one is closed to visitors, and one does not work.",
    );
    expect(all(...Array<SiteHow>(12).fill("up"))).toBe("All of your 12 sites are up.");
  });

  it("puts what does not work on top", () => {
    const entry = (name: string, how: SiteHow) => ({
      site: site({ name }),
      is: { how } as SiteStatus,
    });
    const sorted = [entry("b", "up"), entry("a", "up"), entry("z", "down"), entry("c", "faulty")]
      .sort(byTrouble)
      .map((e) => e.site.name);
    expect(sorted).toEqual(["c", "z", "a", "b"]);
  });

  it("finds it at its domain once that has a certificate", () => {
    const domain = { name: "tulips.example", primary: true };
    const previewDomain = "shop.203-0-113-10.sslip.io";
    expect(addressOf(site({ domains: [domain], previewDomain }))).toBe(previewDomain);
    const ready = { ...domain, certificateNotAfter: timestampNow() };
    expect(addressOf(site({ domains: [ready], previewDomain }))).toBe("tulips.example");
    // There is no page at all names.
    expect(addressOf(site({ domains: [{ ...ready, name: "*.a.example" }], previewDomain }))).toBe(
      previewDomain,
    );
    expect(addressOf(site({ domains: [domain] }))).toBe("tulips.example");
    expect(addressOf(site())).toBe("");
  });

  it("names what it runs", () => {
    expect(runsOn(site({ kind: SiteKind.PHP, phpVersion: "8.4" }))).toBe("PHP 8.4");
    expect(runsOn(site({ kind: SiteKind.PHP, phpVersion: "8.4", wordpress: true }))).toBe(
      "WordPress, on PHP 8.4",
    );
    expect(runsOn(site({ kind: SiteKind.APP, appName: "next" }))).toBe("The app next");
    expect(runsOn(site({ kind: SiteKind.STATIC }))).toBe("Files, as they are");
  });
});

describe("page views", () => {
  it("are none for a site that nobody has counted", () => {
    expect(viewsOf(undefined, "s1")).toEqual(Array(14).fill(0));
  });

  it("are by the day, the week and the month, wherever the reader is", () => {
    const res = create(GetPageViewsResponseSchema, {
      steps: [
        { from: "2026-01-01", views: 3n },
        { from: "2026-12-31", views: 1204n },
      ],
    });
    expect(viewBars(res, "days")).toEqual([
      { name: "January 1", value: 3 },
      { name: "December 31", value: 1204 },
    ]);
    expect(viewBars(res, "weeks")[1]?.name).toBe("Week of December 31");
    expect(viewBars(res, "months")[1]?.name).toBe("December 2026");
  });

  it("are more or fewer than before, or nobody knows", () => {
    expect(compareViews({ more: 1212n }, "14 days")).toBe(
      "in the last 14 days, 1,212 more than before",
    );
    expect(compareViews({ more: -3n }, "13 weeks")).toBe(
      "in the last 13 weeks, 3 fewer than before",
    );
    expect(compareViews({ more: 0n }, "14 days")).toBe("in the last 14 days, as many as before");
    expect(compareViews({}, "12 months")).toBe("in the last 12 months");
  });
});

describe("what is kept", () => {
  it("shows the last seven nights, and does not miss tonight's before it is due", () => {
    const some = [backup(at(30)), backup(at(28)), backup(at(27), { state: BackupState.FAILED })];
    expect(nightsOf(some, now)).toEqual([
      { day: "Thu", kept: false },
      { day: "Fri", kept: false },
      { day: "Sat", kept: false },
      { day: "Sun", kept: false },
      { day: "Mon", kept: true },
      { day: "Tue", kept: false },
      { day: "Wed", kept: true },
    ]);
    expect(nightsOf([backup(at(29))], now).at(-1)).toEqual({ day: "Tue", kept: true });
  });

  it("takes the newest that can be used", () => {
    const gone = backup(at(30), { goneAt: timestampNow() });
    const good = backup(at(29));
    expect(lastBackup([gone, good, backup(at(28))])?.id).toBe(good.id);
    expect(lastBackup([gone])).toBeUndefined();
  });

  it("says which night it was", () => {
    expect(whichNight(backup(at(30)), now)).toBe("last night, 02:14 AM");
    expect(thatNight(backup(at(30)), now)).toBe("last night");
    expect(whichNight(backup(at(30, 8, 2)), now)).toBe("today, 08:02 AM");
    expect(thatNight(backup(at(28)), now)).toBe("Monday, 02:14 AM");
    expect(whichNight(backup(at(2)), now)).toBe("December 2, 02:14 AM");
  });

  it("knows the files and the databases of a site", () => {
    const root = (documentRoot: string) => filesOf(site({ documentRoot }));
    expect(root("/home/anna/sites/shop/public")).toBe("sites/shop");
    expect(root("/home/anna/public_html")).toBe("public_html");
    expect(root("/home/anna/sites/shop-old/public")).toBe("sites/shop-old/public");
    const db = (name: string) => create(BackupDatabaseSchema, { engine: "mariadb", name });
    const names = (...all: string[]) => databasesOf(site(), all.map(db)).map((d) => d.name);
    expect(names("anna_shop", "anna_journal")).toEqual(["anna_shop"]);
    expect(names("anna_wp1")).toEqual(["anna_wp1"]);
    // Which of them it is, only somebody who knows the site can say.
    expect(names("anna_wp1", "anna_wp2")).toEqual([]);
  });
});

describe("when something was", () => {
  it("takes as few words as are clear", () => {
    expect(lately(at(30, 8, 2), now)).toBe("08:02 AM");
    expect(lately(at(29, 23, 59), now)).toBe("Yesterday");
    expect(lately(at(27), now)).toBe("Sunday");
    expect(lately(at(2), now)).toBe("Dec 2");
    expect(sinceWhen(at(30, 7, 30), now)).toBe("07:30 AM");
    expect(sinceWhen(at(29, 18, 55), now)).toBe("yesterday, 06:55 PM");
    expect(sinceWhen(at(2), now)).toBe("December 2");
    expect([30, 29, 27].map((d) => dayHeading(at(d), now))).toEqual([
      "Today",
      "Yesterday",
      "Sunday, December 27",
    ]);
  });
});
