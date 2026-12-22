// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { CatalogOriginSchema, SiteSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { describeNeeds, describeUpgrade, shortages, siteAddress, sitesOf } from "./catalogue.ts";

const mib = 1n << 20n;
const ghost = { name: "Ghost", memoryBytes: 700n * mib, diskBytes: 1800n * mib };

describe("what an app needs", () => {
  it("says it in words", () => {
    expect(describeNeeds(ghost)).toBe("About 700 MiB of memory and 1.8 GiB of disk space");
  });
  it("warns of too little memory and disk space", () => {
    expect(shortages(ghost, 1024n * mib, 4096n * mib)).toEqual([]);
    const short = shortages(ghost, 512n * mib, 1024n * mib);
    expect(short).toHaveLength(2);
    expect(short[0]).toContain("may use 512 MiB of memory, and Ghost needs about 700 MiB");
    expect(short[1]).toContain("1.0 GiB of free disk space");
  });
  it("does not warn of what is not known", () => {
    expect(shortages(ghost, 0n, 0n)).toEqual([]);
  });
});

describe("an app's site", () => {
  const site = create(SiteSchema, {
    previewDomain: "blog-alice.203-0-113-10.sslip.io",
    domains: [{ name: "www.blog.example" }, { name: "blog.example", primary: true }],
    appContainer: { appId: "c1", service: "ghost", containerPort: 2368 },
  });
  it("is at its primary domain, or else its preview", () => {
    expect(siteAddress(site)).toBe("https://blog.example");
    expect(siteAddress({ ...site, domains: [] })).toBe("https://blog-alice.203-0-113-10.sslip.io");
    expect(siteAddress({ domains: [], previewDomain: "" })).toBeUndefined();
    expect(siteAddress(undefined)).toBeUndefined();
  });
  it("is found by the app", () => {
    expect(sitesOf([site, create(SiteSchema)], "c1")).toEqual([site]);
    expect(sitesOf([site], "c2")).toEqual([]);
  });
});

describe("a newer file", () => {
  const upgrade = { revision: 2, notes: "MySQL needs less memory.", file: "x" };
  it("can be used unless the app's was changed", () => {
    expect(describeUpgrade(undefined)).toBeUndefined();
    expect(describeUpgrade(create(CatalogOriginSchema, { revision: 1 }))).toBeUndefined();
    expect(describeUpgrade(create(CatalogOriginSchema, { revision: 1, upgrade }))).toEqual({
      text: "The catalogue has a newer file for this app. MySQL needs less memory.",
      canApply: true,
    });
    expect(
      describeUpgrade(create(CatalogOriginSchema, { revision: 1, changed: true, upgrade })),
    ).toMatchObject({ canApply: false });
  });
});
