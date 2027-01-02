// SPDX-License-Identifier: AGPL-3.0-only

import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { create } from "@bufbuild/protobuf";
import { SiteSchema } from "@innkeeper/api";
import { House } from "lucide-react";
import { describe, expect, it } from "vitest";
import { routeTree } from "../routeTree.gen.ts";
import {
  guideEntries,
  guides,
  hostDoings,
  ownDoings,
  pagesOf,
  pageWords,
  projectDoings,
  quietPages,
  siteDoings,
  sitePages,
} from "./doings.ts";
import type { Entry } from "./find.tsx";
import { fitOf, wordsOf } from "./find.tsx";
import { settingGroups } from "./settings.ts";

const docs = join(__dirname, "../../../../docs/admin");
const src = join(__dirname, "..");

const site = create(SiteSchema, {
  id: "s1",
  projectId: "p1",
  name: "shop",
  wordpress: true,
  domains: [{ name: "shop.example", primary: true }],
});
const copy = create(SiteSchema, {
  id: "s2",
  projectId: "p1",
  name: "shop-copy",
  wordpress: true,
  domains: [{ name: "brave-otter.example", primary: true }],
  copy: { ofSiteId: "s1", ofSiteName: "shop" },
});
const all: Entry[] = [
  ...projectDoings("p1", { canManage: true, mail: "tulips.example" }),
  ...ownDoings({ asks: true, pays: true, invites: true }),
  ...hostDoings({ can: () => true, staff: true, customers: true, sells: true, support: true }),
  ...siteDoings(site, { canManage: true, into: () => {} }),
  ...sitePages(site),
  ...siteDoings(copy, { canManage: true, into: () => {} }),
  ...sitePages(copy),
  ...quietPages("p1"),
];

/** All of the program that people see. */
function source(dir = src): string {
  return readdirSync(dir, { withFileTypes: true })
    .flatMap((f) => {
      if (f.isDirectory()) return [source(join(dir, f.name))];
      return /\.tsx?$/.test(f.name) && !/\.test\.|\.gen\.|doings/.test(f.name)
        ? [readFileSync(join(dir, f.name), "utf8")]
        : [];
    })
    .join("\n");
}

// biome-ignore lint/suspicious/noExplicitAny: the tree has a type of its own for each route
const paths = (route: any): string[] => [
  route.options.path ?? "",
  ...Object.values(route.children ?? {}).flatMap((c) => paths(c)),
];

describe("what people can do", () => {
  it("leads to pages that there are", () => {
    const known = paths(routeTree)
      .filter(Boolean)
      .map(
        (p) =>
          new RegExp(
            `^/?${p
              .replace(/^\//, "")
              .replace(/\/\{-\$\w+\}/g, "(/[^/]+)?")
              .replace(/\$\w+/g, "[^/]+")
              .replace(/\/$/, "")}$`,
          ),
      );
    for (const e of all.filter((e) => e.to?.startsWith("/"))) {
      const inside = e.to?.replace(/^\/(panel|console)\/?/, "") ?? "";
      expect(
        known.some((k) => k.test(inside) || k.test(e.to ?? "")),
        `${e.label}: ${e.to}`,
      ).toBe(true);
    }
  });

  it("names cards that their pages have", () => {
    const text = source();
    const titles = all
      .map((e) => e.asked?.show)
      .filter((s) => s !== undefined)
      // The settings have these from a list.
      .filter((s) => !(Object.values(settingGroups) as string[]).includes(s));
    expect(titles.length).toBeGreaterThan(7);
    for (const title of titles) {
      const words = title.replace(/[()]/g, "\\$&");
      expect(text, title).toMatch(new RegExp(`(title|aria-label)(=|: | = )\\{?[^\\n]*"${words}"`));
    }
  });

  it("has a name of its own for each", () => {
    const ids = all.map((e) => e.id);
    expect(ids.filter((id, n) => ids.indexOf(id) !== n)).toEqual([]);
  });

  it("is found by the words that people have for it", () => {
    const find = (typed: string) =>
      all.filter((e) => (fitOf(wordsOf(typed), e.label, e.words) ?? 3) < 3).map((e) => e.label);
    for (const [typed, label] of [
      ["mail", "Add a mailbox"],
      ["how do I create an email address", "Add a mailbox"],
      ["redirect mail", "Forward an address to somebody"],
      ["restore", "Take shop back to an earlier day"],
      ["undo shop", "Take shop back to an earlier day"],
      ["clear cache", "Make new fast pages for shop"],
      ["php version", "What it runs of shop"],
      ["wp-admin", "Edit shop in WordPress"],
      ["credit card", "Give another card"],
      ["invoice", "Write a bill"],
      ["unblock ip", "Let an address in again"],
      ["whitelist", "Never shut out an address"],
      ["smtp", "Set how emails are sent"],
      ["s3 bucket", "Set where backups are kept"],
      ["coupon", "Make a voucher"],
      ["cancel contract", "Cancel something"],
      ["ssh key", "Let a program in by SSH or SFTP"],
      ["error log", "Logs of shop"],
      ["staging", "Make a copy of shop"],
      ["auto update", "Updates of WordPress of shop"],
      ["push live", "Bring the changes in shop-copy to shop"],
    ] as const) {
      expect(find(typed), typed).toContain(label);
    }
  });

  it("knows a copy from a site that has visitors", () => {
    const labels = (s: typeof site) => [
      ...siteDoings(s, { canManage: true, own: true, into: () => {} }).map((e) => e.label),
      ...sitePages(s, true).map((e) => e.label),
    ];
    const only = (a: typeof site, b: typeof site) =>
      labels(a).filter((l) => !labels(b).includes(l));
    expect(only(site, copy)).toEqual([
      "Make a copy of it",
      "Make new fast pages",
      "Updates of WordPress",
      "Fast pages",
    ]);
    expect(only(copy, site)).toEqual([
      "Bring the changes to shop",
      "What was changed in the copy",
      "Mail that it did not send",
    ]);
  });

  it("changes nothing for whoever may not", () => {
    expect(projectDoings("p1", { canManage: false })).toEqual([]);
    expect(siteDoings(site, { canManage: false, into: () => {} }).map((e) => e.label)).toEqual([
      "Open shop",
    ]);
    expect(
      hostDoings({ can: () => false, staff: true, customers: true, sells: true, support: true }),
    ).toEqual([]);
    expect(
      hostDoings({ can: () => true, staff: false, customers: true, sells: false, support: true })
        .map((e) => e.label)
        .filter((l) => /server|staff|bill|product|address/i.test(l)),
    ).toEqual([]);
  });
});

describe("pages", () => {
  it("are those of the menu, with other words for them", () => {
    const pages = pagesOf([
      {
        entries: [
          { label: "Overview", icon: House, to: "/console" },
          {
            label: "Security",
            icon: House,
            to: "/console/advice",
            tabs: [
              { label: "Advice", to: "/console/advice" },
              { label: "Guard", to: "/console/guard" },
            ],
          },
          { label: "Email", icon: House, to: "/panel/projects/p1/email" },
        ],
      },
    ]);
    expect(pages.map((p) => [p.label, p.hint])).toEqual([
      ["Overview", "page"],
      ["Advice", "page, under Security"],
      ["Guard", "page, under Security"],
      ["Email", "page"],
    ]);
    expect(pages[2]?.words).toBe(pageWords["/console/guard"]);
    expect(pages[3]?.words).toBe(pageWords.email);
  });
});

describe("guides", () => {
  it("are all that there are, by their own titles", () => {
    expect(guides.map((g) => g.file).sort()).toEqual(readdirSync(docs).sort());
    for (const g of guides) {
      expect(readFileSync(join(docs, g.file), "utf8").split("\n")[0]).toBe(`# ${g.title}`);
    }
    expect(guideEntries[0]?.to).toMatch(/^https:\/\/github\.com\/.*\.md$/);
  });
});
