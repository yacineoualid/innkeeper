// SPDX-License-Identifier: AGPL-3.0-only

import { readdirSync, readFileSync } from "node:fs";
import type { DescService } from "@bufbuild/protobuf";
import * as api from "@innkeeper/api";
import { expect, it } from "vitest";

const isService = (x: unknown): x is DescService =>
  typeof x === "object" && x !== null && "kind" in x && x.kind === "service";

/**
 * asks.txt has all that the pages ask Innkeeper for. Pages change their place and their look, and
 * nothing may get lost on the way (docs/ui-plan.md). Whoever takes something away on purpose, or
 * adds something, brings the list up to date with `pnpm test asks -u`, and a reviewer sees it.
 */
it("asks for what it always did", async () => {
  const pages = readdirSync(import.meta.dirname, { recursive: true, encoding: "utf8" })
    .filter((f) => /\.tsx?$/.test(f) && !/\.test\.tsx?$|test-|routeTree/.test(f))
    .map((f) => readFileSync(`${import.meta.dirname}/${f}`, "utf8"))
    .join("\n");
  const names = new Set([...pages.matchAll(/\.(\w+)\b/g)].map((m) => m[1]));
  const asks = (Object.values(api) as unknown[])
    .filter(isService)
    .filter((s) => pages.includes(s.name))
    .flatMap((s) =>
      s.methods.filter((m) => names.has(m.localName)).map((m) => `${s.name}.${m.localName}`),
    );
  await expect(`${asks.sort().join("\n")}\n`).toMatchFileSnapshot("asks.txt");
});
