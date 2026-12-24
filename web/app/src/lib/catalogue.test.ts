// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  CatalogLanguageSchema,
  CatalogOriginSchema,
  InstallationState,
  SiteSchema,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  describeInstallation,
  describeNeeds,
  describeUpgrade,
  shortages,
  siteAddress,
  sitesOf,
  suggestLanguage,
  suggestUserName,
} from "./catalogue.ts";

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
  it("warns of a project's own limit on disk space", () => {
    expect(shortages(ghost, 0n, 0n, 1800n * mib)).toEqual([]);
    expect(shortages(ghost, 0n, 0n, 300n * mib)).toEqual([
      "This project has 300 MiB of its disk space left, and Ghost needs about 1.8 GiB. Raise the project's limit first, or delete what is not needed.",
    ]);
    expect(shortages(ghost, 0n, 0n, 0n)).toHaveLength(1);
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

describe("an app on its way into a site", () => {
  const app = { appName: "WordPress", message: "" };
  it("says how far it is", () => {
    expect(describeInstallation({ ...app, state: InstallationState.WAITING })).toMatchObject({
      label: "Installing WordPress",
      text: "WordPress is being installed. The server gets ready for it.",
    });
    const message = "Waiting for the database.";
    expect(describeInstallation({ ...app, message, state: InstallationState.RUNNING }).text).toBe(
      "WordPress is being installed. Waiting for the database.",
    );
  });
  it("says why it failed, with its output apart", () => {
    const message = "it stopped (exit-code)\nDownloading WordPress.\nError: no network";
    expect(describeInstallation({ ...app, message, state: InstallationState.FAILED })).toEqual({
      label: "WordPress not installed",
      tone: "danger",
      text: "WordPress could not be installed. It stopped (exit-code).",
      output: ["Downloading WordPress.", "Error: no network"],
    });
  });

  it("suggests the browser's language", () => {
    const of = (...codes: string[]) =>
      codes.map((code) => create(CatalogLanguageSchema, { code, name: code }));
    const all = of("en_US", "ar", "de_DE", "de_DE_formal", "de_AT", "fr_CA", "fr_FR", "pt_BR");
    for (const [browser, want] of [
      ["fr-FR", "fr_FR"],
      ["fr-CA", "fr_CA"],
      ["fr-CH", "fr_FR"],
      ["fr", "fr_FR"],
      ["de", "de_DE"],
      ["de-AT", "de_AT"],
      ["ar-EG", "ar"],
      ["pt-PT", "pt_BR"],
      ["en-GB", "en_US"],
      ["tlh", "en_US"],
      ["", "en_US"],
    ]) {
      expect(suggestLanguage(all, browser ?? ""), browser).toBe(want);
    }
    expect(suggestLanguage([], "fr")).toBe("");
  });

  it("suggests a user name that the server takes", () => {
    expect(suggestUserName("ada@example.com")).toBe("ada");
    expect(suggestUserName("Ada.Lovelace+blog@example.com")).toBe("ada.lovelace.blog");
    expect(suggestUserName("_x_@example.com")).toBe("");
    expect(suggestUserName("")).toBe("");
  });
});
