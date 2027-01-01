// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { BackupTarget, Profile, SetupAnswersSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { pageWords } from "./doings.ts";
import { Permission } from "./session.ts";
import {
  isFor,
  isSought,
  listed,
  pagesOfProfile,
  placeSays,
  type SettingId,
  setElsewhere,
  settingNames,
} from "./settings.ts";
import { Feature } from "./setup.ts";

const ids = Object.keys(settingNames) as SettingId[];
const found = (typed: string) => ids.filter((id) => isSought(typed, id));
const everything = () => true;
const features = Object.values(Feature);

describe("finding a setting", () => {
  it("knows other words for it", () => {
    expect(found("")).toEqual(ids);
    expect(found("smtp")).toEqual(["relay", "projectMail"]);
    expect(found("S3")).toEqual(["place"]);
    expect(found("backup")).toEqual(["place", "keep", "own", "kit"]);
    expect(found("recovery kit")).toEqual(["kit"]);
    expect(found("dns")).toEqual(["nameServers", "copies", "projectMail"]);
    expect(found("let's encrypt")).toEqual(["contact"]);
    expect(found("unicorn")).toEqual([]);
    // What is said of it now.
    expect(isSought("nordlicht", "place", "nordlicht-backups")).toBe(true);
  });

  it("says what is set elsewhere, to whoever may do it and where it is there", () => {
    const names = (typed: string, can = everything as (p: string) => boolean, has = features) =>
      setElsewhere(typed, can, has).map((e) => e.name);
    expect(names("")).toEqual([]);
    expect(names("stripe")).toEqual(["Ways to pay"]);
    expect(names("stripe", everything, [])).toEqual([]);
    expect(names("stripe", (p) => p !== Permission.SalesRead)).toEqual([]);
    expect(names("logo")).toContain("Your name, logo and colours");
    expect(names("port 25")).toEqual(["Ports, and who gets in"]);
  });

  it("leads only to pages that are there", () => {
    const own = ["/console/account", "/console/support/settings"];
    for (const typed of "email stripe vat bank logo port spam role ban version api desk plan passkey late".split(
      " ",
    ))
      for (const e of setElsewhere(typed, everything, features))
        expect([...Object.keys(pageWords), ...own], `${typed}: ${e.to}`).toContain(e.to);
  });
});

describe("what settings say", () => {
  it("puts names in a row", () => {
    expect([[], ["a"], ["a", "b"], ["a", "b", "c"]].map(listed)).toEqual([
      "",
      "a",
      "a and b",
      "a, b and c",
    ]);
  });

  it("says what an installation is for, and which pages that gives", () => {
    expect(isFor(Profile.COMMERCIAL_SINGLE)).toBe("You sell hosting, on one server");
    expect(pagesOfProfile([])).toMatch(
      /^There are no pages for customers who sign in here, a shop with bills, tickets, resellers or more servers\.$/,
    );
    expect(pagesOfProfile([Feature.Customers, Feature.MultiServer])).toBe(
      "There are pages for customers who sign in here and more servers, and none for a shop with bills, tickets or resellers.",
    );
    expect(pagesOfProfile(features)).toMatch(/resellers and more servers\.$/);
  });

  it("says where backups go", () => {
    const says = (backups?: MessageInitShape<typeof SetupAnswersSchema>["backups"]) =>
      placeSays(create(SetupAnswersSchema, { backups }));
    expect(says()).toBe("Nowhere: nothing is backed up");
    expect(says({ target: BackupTarget.LOCAL, localPath: "/b" })).toBe("Into /b, on this server");
    expect(
      says({
        target: BackupTarget.S3,
        s3: { bucket: "b", endpoint: "https://s3.example.com/path" },
      }),
    ).toBe("To the bucket b, at s3.example.com");
    expect(says({ target: BackupTarget.REMOTE })).toMatch(/^Nowhere: another server/);
  });
});
