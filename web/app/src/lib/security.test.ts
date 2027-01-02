// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  AdviceGrade,
  AdviceSchema,
  BackupState,
  FakesAdvice,
  FoundFileKind,
  FoundFileSchema,
  GetFileCheckResponseSchema,
  ListBackupsResponseSchema,
  MailDomainSchema,
  SiteSchema,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { foundTitle, howSafe, type Known, looked, some } from "./security.ts";

const now = new Date("2026-12-31T09:00:00");
const inDays = (n: number) => timestampFromDate(new Date(now.getTime() + n * 86_400_000));

const say = (k: Omit<Known, "at">) =>
  looked({ at: "/p", advice: [], ...k }, now).map(
    (r) =>
      `${r.state} ${r.title}: ${r.says}${r.button ? ` [${r.button.label} ${r.button.to}]` : ""}`,
  );

const site = (name: string, certificates: (number | undefined)[]) =>
  create(SiteSchema, {
    name,
    domains: certificates.map((d, n) => ({
      name: `${n === 0 ? "" : "www."}${name}.example`,
      certificateNotAfter: d === undefined ? undefined : inDays(d),
    })),
  });

const backups = (more: MessageInitShape<typeof ListBackupsResponseSchema>) =>
  create(ListBackupsResponseSchema, more);

const good = (days: number) => ({
  state: BackupState.SUCCEEDED,
  startedAt: inDays(days),
  endedAt: inDays(days),
});

describe("what was looked at", () => {
  it("says nothing of what is not known yet", () => {
    expect(looked({ at: "/p" }, now)).toEqual([]);
    expect(say({ sites: [], versions: [], mail: [] })).toEqual([]);
  });

  it("does not say that there is nothing where nobody could look", () => {
    const check = (more: MessageInitShape<typeof GetFileCheckResponseSchema>) =>
      say({ check: create(GetFileCheckResponseSchema, more) })[0];
    expect(check({})).toMatch(/^unknown Harmful files: Nobody has looked yet/);
    expect(check({ lookedAt: inDays(-0.3), partial: true })).toMatch(
      /^unknown Harmful files: None so far\. There was no time for all files/,
    );
    expect(check({ lookedAt: inDays(-0.3), problem: "The server is away." })).toBe(
      "unknown Harmful files: The server is away.",
    );
    expect(check({ lookedAt: inDays(-0.3), files: 1n })).toMatch(/^good .*None in 1 file, /);
  });

  it("worries about a certificate that was not renewed, and names one that is still to come", () => {
    expect(say({ sites: [site("shop", [60, 5])] })).toEqual([
      expect.stringMatching(
        /^bad The certificate of www\.shop\.example was not renewed: It runs out on .*\. Then browsers warn of the site \[See why \/p\/sites\/shop\/address\]$/,
      ),
    ]);
    expect(say({ sites: [site("shop", [60, undefined]), site("new", [undefined])] })).toEqual([
      "unknown Certificates: www.shop.example and new.example have none yet. It comes with the first visit, once the domain leads here [See where it leads /p/sites/shop/address]",
    ]);
    expect(say({ sites: [site("shop", [60])] })).toEqual([
      "good Certificates: One, and it renews by itself",
    ]);
  });

  it("knows when a backup is missing", () => {
    expect(say({ backups: backups({}) })).toEqual([
      "bad Backups: This project is not backed up [Look at them /p/backups]",
    ]);
    expect(say({ backups: backups({ place: {} }) })[0]).toMatch(/^unknown Backups: There is none/);
    expect(say({ backups: backups({ place: {}, backups: [good(-0.3)] }) })).toEqual([
      "good Backups: The last good one is from last night",
    ]);
    expect(say({ backups: backups({ place: {}, backups: [good(-3)] }) })[0]).toMatch(
      /^bad Backups/,
    );
  });

  it("says of mail what others report of it", () => {
    const mail = (...all: FakesAdvice[]) =>
      say({
        mail: all.map((fakes, n) => ({
          domain: create(MailDomainSchema, { name: `${n}.example` }),
          fakes,
        })),
      });
    expect(mail(FakesAdvice.DONE)).toEqual(["good Mail in your name: Others refuse fakes"]);
    expect(mail(FakesAdvice.DONE, FakesAdvice.READY)).toEqual([
      "better Mail in your name: Others can still write as 1.example [Have fakes refused /p/email/1.example]",
    ]);
    expect(mail(FakesAdvice.READY, FakesAdvice.OWN_FAIL)[0]).toMatch(/could not prove/);
    // Those of which nobody has reported yet say nothing.
    expect(mail(FakesAdvice.DONE, FakesAdvice.NO_REPORTS)).toEqual([]);
  });

  it("has what is not right in the place of what is, and keeps what it does not know", () => {
    const advice = (id: string, grade: AdviceGrade, title: string) =>
      create(AdviceSchema, { id, grade, title, why: "It is so. And so.", link: "/x" });
    const rows = looked(
      {
        at: "/p",
        sites: [create(SiteSchema, { name: "a", phpVersion: "7.4" })],
        backups: backups({ place: {}, backups: [good(-0.3)] }),
        advice: [
          advice("something-new:1", AdviceGrade.BETTER, "Something new"),
          advice("nightly-off:1", AdviceGrade.SOON, "The project has no nightly backup"),
          advice("php:1", AdviceGrade.NOW, "The site a runs on PHP 7.4"),
          // Its files are on the lamp, or have a line of their own.
          advice("files:1", AdviceGrade.NOW, "Files look harmful"),
        ],
      },
      now,
    );
    expect(rows.map((r) => `${r.state} ${r.title}, ${r.says} ${r.button?.label}`)).toEqual([
      "bad The site a runs on PHP 7.4, It is so Take a newer one",
      "better The project has no nightly backup, It is so Turn it on",
      "better Something new, It is so Go there",
    ]);
    expect(howSafe(rows)).toEqual({ title: "One thing should not wait", light: 0.35 });
    expect(howSafe(rows.slice(1)).title).toBe("Nothing is wrong. Two things could be better");
    expect(howSafe([]).title).toBe("All is as it should be");
    expect(howSafe([], true).title).toMatch(/Now close the hole$/);
  });
});

it("names a few of many", () => {
  expect(some([])).toBe("");
  expect(some(["a"])).toBe("a");
  expect(some(["a", "b"])).toBe("a and b");
  expect(some(["a", "b", "c"])).toBe("a, and two more");
});

it("says in which site files were found, if it is one", () => {
  const at = (path: string) => create(FoundFileSchema, { path, kind: FoundFileKind.OUT_OF_PLACE });
  expect(foundTitle([at("sites/shop/public/x.php")])).toBe("A file in shop does not belong there");
  expect(foundTitle([at("sites/shop/x.php"), at("sites/shop/y.php")])).toBe(
    "Two files in shop do not belong there",
  );
  expect(foundTitle([at("sites/shop/x.php"), at("sites/blog/y.php")])).toBe(
    "Two files do not belong there",
  );
  expect(foundTitle([at("tricks/x.php")])).toBe("A file does not belong there");
});
