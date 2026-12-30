// SPDX-License-Identifier: AGPL-3.0-only

import type { Page } from "@playwright/test";

/** Calls the API as the panel does, in the session of a page. */
export async function call<T>(page: Page, method: string, request: unknown): Promise<T> {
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

/** How many of a list are what. */
export function counted<T>(list: T[], what: (x: T) => string): Record<string, number> {
  const out: Record<string, number> = {};
  for (const x of list) out[what(x)] = (out[what(x)] ?? 0) + 1;
  return out;
}
