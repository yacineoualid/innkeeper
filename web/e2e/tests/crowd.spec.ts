// SPDX-License-Identifier: AGPL-3.0-only

import { execSync } from "node:child_process";
import { expect, type Page, test } from "@playwright/test";
import { firstAdministrator, wizard } from "../lib/newcomer.ts";
import { addVirtualAuthenticator } from "../lib/passkey.ts";
import { settings } from "../lib/settings.ts";

// The first part of P2's exit check (docs/p2-plan.md, ADR-0043): a server full of projects,
// some of which behave badly, on which the pages of the others stay fast. It needs a new
// server of its own, and its setup link.

const count = settings.crowd;
const bad = Math.max(5, Math.round(count / 10));

/** test/server/crowd.sh on the server. */
function crowd(...args: (string | number)[]) {
  execSync([settings.crowdCheck, ...args].join(" "), { stdio: "inherit", timeout: 25 * 60_000 });
}

/** Calls the API as the panel does, in its session. */
async function call<T>(page: Page, method: string, request: unknown): Promise<T> {
  return page.evaluate(
    async ([m, body]) => {
      const res = await fetch(`/rpc/innkeeper.${m}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: body ?? "{}",
      });
      if (!res.ok) throw new Error(`${m}: ${res.status} ${await res.text()}`);
      return res.json();
    },
    [method, JSON.stringify(request)] as const,
  ) as Promise<T>;
}

/** How many of the things are in each state. */
function states(list: { state?: string }[]): Record<string, number> {
  const out: Record<string, number> = {};
  for (const x of list) out[x.state ?? "?"] = (out[x.state ?? "?"] ?? 0) + 1;
  return out;
}

test(`a server with ${count} projects, ${bad} of which behave badly`, async ({ browser }) => {
  test.skip(
    settings.setupURL === "" || settings.crowdCheck === "",
    "IK_SETUP_URL or IK_CROWD_CHECK is not set",
  );
  test.setTimeout(60 * 60_000);
  const page = await (await browser.newContext()).newPage();
  await addVirtualAuthenticator(page);
  await firstAdministrator(page);
  await wizard(page);
  crowd("crowd-names", count);

  const begun = Date.now();
  const since = () => `${((Date.now() - begun) / 1000).toFixed(0)} seconds`;
  const projects: string[] = [];
  const make = async (i: number) => {
    const name = `crowd${String(i).padStart(3, "0")}`;
    const limits = { cpuPercent: 100, memoryBytes: String(512 << 20), processes: 100 };
    const made = await call<{ account: { id: string } }>(
      page,
      "hosting.v1.HostingService/CreateAccount",
      { name, limits },
    );
    await call(page, "hosting.v1.SiteService/CreateSite", {
      projectId: made.account.id,
      name: "web",
      kind: i % 5 === 0 ? "SITE_KIND_STATIC" : "SITE_KIND_PHP",
      domain: `${name}.innkeeper.test`,
    });
    projects.push(made.account.id);
  };
  // Four at a time, as somebody who moves in with everything.
  for (let i = 1; i <= count; i += 4) {
    await Promise.all([0, 1, 2, 3].filter((n) => i + n <= count).map((n) => make(i + n)));
  }
  console.log(`${count} projects are asked for after ${since()}`);
  await expect
    .poll(
      async () => {
        const list = await call<{ accounts: { state?: string }[] }>(
          page,
          "hosting.v1.HostingService/ListAccounts",
          {},
        );
        return states(list.accounts);
      },
      { timeout: 15 * 60_000, intervals: [5_000] },
    )
    .toEqual({ ACCOUNT_STATE_READY: count });
  console.log(`they are ready after ${since()}`);
  await expect
    .poll(
      async () => {
        const all: { state?: string }[] = [];
        for (const projectId of projects) {
          const r = await call<{ sites: { state?: string }[] }>(
            page,
            "hosting.v1.SiteService/ListSites",
            { projectId },
          );
          all.push(...r.sites);
        }
        return states(all);
      },
      { timeout: 10 * 60_000, intervals: [5_000] },
    )
    .toEqual({ SITE_STATE_READY: count });
  console.log(`their sites are ready after ${since()}`);

  // The staff's pages have all of them.
  for (const [address, name] of [
    ["/panel", `crowd${String(count).padStart(3, "0")}`],
    ["/console/accounts", "crowd001"],
    ["/console/advice", "Advice"],
    ["/console", "Overview"],
  ] as const) {
    const t = Date.now();
    await page.goto(address);
    await expect(page.getByText(name).first()).toBeVisible({ timeout: 10_000 });
    console.log(`${address} takes ${Date.now() - t} ms`);
  }

  crowd("crowd-pages", count);
  crowd("crowd-rounds", count, bad);
});
