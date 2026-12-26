// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { SiteAccessKind, SiteAccessSchema, SiteHeaderSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { carefulHeaders, describeAccess, parseRedirects, splitList } from "./siterules.ts";

describe("parseRedirects", () => {
  const read = (text: string) =>
    parseRedirects(text).redirects.map((r) => `${r.from} ${r.to}${r.forNow ? " for now" : ""}`);

  it("reads what people have", () => {
    expect(
      read(
        `/a /b
# a remark

/c, https://x.example/d
/e -> /f
/g	/h 302
/i /j 301
Redirect 301 /k /l
Redirect /m /n
RedirectPermanent /o /p
redirecttemp /q /r`,
      ),
    ).toEqual([
      "/a /b",
      "/c https://x.example/d",
      "/e /f",
      "/g /h for now",
      "/i /j",
      "/k /l",
      "/m /n for now",
      "/o /p",
      "/q /r for now",
    ]);
  });

  it("says which line it cannot read", () => {
    expect(parseRedirects("/a /b\nold new").problem).toMatch(/^Line 2 needs/);
    expect(parseRedirects("/a /b /c").problem).toMatch(/^Line 1/);
    expect(parseRedirects("RedirectMatch ^/a$ /b").problem).toMatch(/^Line 1/);
  });
});

it("says who may come in", () => {
  const rule = (kind: SiteAccessKind, networks: string[] = [], users: string[] = []) =>
    describeAccess(
      create(SiteAccessSchema, {
        path: "/",
        kind,
        networks,
        users: users.map((name) => ({ name })),
      }),
    );
  expect(rule(SiteAccessKind.PASSWORD, [], ["anna", "bert"])).toBe("With a password: anna, bert");
  expect(rule(SiteAccessKind.ONLY_FROM, ["1", "2", "3", "4", "5", "6", "7"])).toBe(
    "Only from 1, 2, 3, 4, 5 and 2 more",
  );
  expect(rule(SiteAccessKind.NEVER_FROM, ["203.0.113.7"])).toBe("Not from 203.0.113.7");
  expect(rule(SiteAccessKind.EVERYBODY)).toBe("Everybody");
});

it("offers the headers that are missing, and splits lists", () => {
  const have = [create(SiteHeaderSchema, { name: "x-frame-options", value: "DENY" })];
  expect(carefulHeaders(have).map((h) => h.name)).toEqual([
    "Strict-Transport-Security",
    "X-Content-Type-Options",
    "Referrer-Policy",
  ]);
  expect(splitList(" a, b\nc ; d\n")).toEqual(["a", "b", "c", "d"]);
});
