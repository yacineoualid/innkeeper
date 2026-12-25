// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { InstallationState, SiteKind, SiteSchema, SiteState } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  checkPathPrefix,
  checkPhpSettings,
  checkSiteName,
  closedSiteAddress,
  describeSiteState,
  kindLabel,
  phpVersionLabel,
  phpVersionWarning,
  serverHasSite,
  siteRefreshInterval,
} from "./sites.ts";

describe("sites", () => {
  it("checks path prefixes as the server does", () => {
    for (const ok of ["/api", "/api/v1", "/.well-known/x", "/a-b_c~d.e", "/@user"]) {
      expect(checkPathPrefix(ok), ok).toBeUndefined();
    }
    expect(checkPathPrefix("")).toBe("Enter a path, such as /api.");
    for (const bad of [
      "/",
      "api",
      "/api/",
      "/api//v1",
      "/api/../x",
      "/./api",
      `/${"a".repeat(256)}`,
    ]) {
      expect(checkPathPrefix(bad), bad).toBe(
        "A path starts with a slash and does not end with one, such as /api.",
      );
    }
    for (const bad of ["/a b", "/a?b", "/a#b", "/a%2f", "/a\\b", "/caf\u00e9"]) {
      expect(checkPathPrefix(bad), bad).toMatch(/without spaces/);
    }
  });

  it("labels kinds and PHP versions", () => {
    expect(kindLabel({ kind: SiteKind.STATIC, phpVersion: "8.3", appName: "" })).toBe("Static");
    expect(kindLabel({ kind: SiteKind.PHP, phpVersion: "8.3", appName: "" })).toBe("PHP 8.3");
    expect(kindLabel({ kind: SiteKind.APP, phpVersion: "", appName: "api" })).toBe("App: api");
    expect(phpVersionLabel({ version: "8.4", isDefault: true, securitySupported: true })).toBe(
      "8.4 (default)",
    );
    expect(phpVersionLabel({ version: "8.3", isDefault: false, securitySupported: true })).toBe(
      "8.3",
    );
    expect(phpVersionLabel({ version: "7.4", isDefault: false, securitySupported: false })).toBe(
      "7.4, no security fixes",
    );
  });

  it("warns about versions without security fixes, with the date in UTC", () => {
    expect(phpVersionWarning(undefined)).toBeUndefined();
    expect(phpVersionWarning({ version: "8.4", securitySupported: true })).toBeUndefined();
    const warning = phpVersionWarning({
      version: "8.1",
      securitySupported: false,
      securitySupportUntil: timestampFromDate(new Date(Date.UTC(2025, 11, 31))),
    });
    expect(warning).toMatch(/PHP 8\.1 since/);
    expect(warning).toMatch(/2025/);
    expect(warning).toMatch(/31/);
  });

  it("checks PHP settings against the server's ranges", () => {
    const ok = { memoryLimitMib: 256, uploadMaxMib: 64, maxExecutionSeconds: 60 };
    expect(checkPhpSettings(ok)).toBeUndefined();
    expect(checkPhpSettings({ ...ok, memoryLimitMib: 31 })).toMatch(/memory/);
    expect(checkPhpSettings({ ...ok, uploadMaxMib: 2049 })).toMatch(/upload/);
    expect(checkPhpSettings({ ...ok, maxExecutionSeconds: Number.NaN })).toMatch(/execution/);
  });

  it("refreshes often while a site is being applied", () => {
    expect(siteRefreshInterval([])).toBe(15_000);
    expect(siteRefreshInterval([{ state: SiteState.READY }])).toBe(15_000);
    expect(siteRefreshInterval([{ state: SiteState.READY }, { state: SiteState.APPLYING }])).toBe(
      3_000,
    );
    expect(siteRefreshInterval([{ state: SiteState.WAITING }])).toBe(3_000);
    // An app is on its way into it.
    const installation = (state: InstallationState) =>
      create(SiteSchema, { state: SiteState.READY, installation: { state } });
    expect(siteRefreshInterval([installation(InstallationState.RUNNING)])).toBe(3_000);
    expect(siteRefreshInterval([installation(InstallationState.FAILED)])).toBe(15_000);
  });

  it("puts a closed site's key after the #, where the page reads it", () => {
    const url = "https://blog.example/.innkeeper/open";
    const address = new URL(closedSiteAddress({ url, key: "k_-9", path: "/ghost?a=1&b=2#x" }));
    expect(address.href.startsWith(`${url}#`)).toBe(true);
    expect(address.search).toBe("");
    const params = new URLSearchParams(address.hash.slice(1));
    expect(params.get("key")).toBe("k_-9");
    expect(params.get("to")).toBe("/ghost?a=1&b=2#x");
  });

  it("knows whether the server has a site's last change", () => {
    expect(serverHasSite({ state: SiteState.APPLYING })).toBe(false);
    expect(serverHasSite({ state: SiteState.WAITING })).toBe(false);
    expect(serverHasSite({ state: SiteState.READY })).toBe(true);
    expect(serverHasSite({ state: SiteState.FAILED })).toBe(true);
  });

  it("checks site names", () => {
    expect(checkSiteName("blog")).toBeUndefined();
    expect(checkSiteName("my-shop2")).toBeUndefined();
    expect(checkSiteName("")).toBe("Enter a name for the site.");
    expect(checkSiteName("ab")).toMatch(/3 to 32/);
    expect(checkSiteName("shop-")).toMatch(/3 to 32/);
  });

  it("describes states, with the server's message when something is wrong", () => {
    expect(describeSiteState({ state: SiteState.READY, reason: "", message: "" }).label).toBe(
      "Ready",
    );
    expect(
      describeSiteState({
        state: SiteState.FAILED,
        reason: "EdgeNotRunning",
        message: "innkeeper-edge does not answer",
      }),
    ).toEqual({
      label: "Failed",
      tone: "danger",
      detail: "Innkeeper-edge does not answer. (EdgeNotRunning)",
    });
  });
});
