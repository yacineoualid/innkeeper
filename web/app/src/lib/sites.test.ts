// SPDX-License-Identifier: AGPL-3.0-only

import { SiteState } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { checkSiteName, describeSiteState, siteRefreshInterval } from "./sites.ts";

describe("sites", () => {
  it("refreshes often while a site is being applied", () => {
    expect(siteRefreshInterval([])).toBe(15_000);
    expect(siteRefreshInterval([{ state: SiteState.READY }])).toBe(15_000);
    expect(siteRefreshInterval([{ state: SiteState.READY }, { state: SiteState.APPLYING }])).toBe(
      3_000,
    );
    expect(siteRefreshInterval([{ state: SiteState.WAITING }])).toBe(3_000);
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
