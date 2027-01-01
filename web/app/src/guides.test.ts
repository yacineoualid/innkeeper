// SPDX-License-Identifier: AGPL-3.0-only

import { readdirSync, readFileSync } from "node:fs";
import { create } from "@bufbuild/protobuf";
import { GetCurrentUserResponseSchema, GetInstallationResponseSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { consoleNav } from "./lib/nav.ts";
import { Permission } from "./lib/session.ts";

const guides = `${import.meta.dirname}/../../../docs/admin`;

/** Steps that do not stand so in the pages: what differs each time, and what is in other programs. */
const notOurs = [
  "Console",
  "Panel",
  "the project",
  "the server",
  "the site",
  // Of WordPress.
  "Plugins",
  "Must-Use",
  // Of WHMCS.
  "Configuration",
  "System Settings",
  "Manage API Credentials",
  // Of GitHub.
  "Watch",
  "Custom",
  "Releases",
  // What the page puts together: of names, of a language, and of a firm.
  "Start with Small, Medium, Large",
  "Write it in German, too…",
  "New sites of",
];

/** The text of the pages. What is put in by the page, such as a name, is "…", as in the guides. */
function pagesText(): string {
  let text = readdirSync(import.meta.dirname, { recursive: true, encoding: "utf8" })
    .filter((f) => /\.tsx?$/.test(f) && !/\.test\.tsx?$|test-|routeTree/.test(f))
    .map((f) => readFileSync(`${import.meta.dirname}/${f}`, "utf8"))
    .join("\n")
    .replaceAll('{" "}', " ");
  const asWritten = text;
  for (let before = ""; before !== text; ) {
    before = text;
    text = text.replace(/\$?\{[^{}]*\}/g, "…");
  }
  return `${asWritten}\n${text}`.replaceAll("’", "'").replace(/\s+/g, " ").toLowerCase();
}

/** What leads somewhere in a guide: a path, or a button in bold that opens something. */
function* steps(): Generator<{ at: string; path: string[] }> {
  for (const file of readdirSync(guides).filter((f) => f.endsWith(".md"))) {
    const text = readFileSync(`${guides}/${file}`, "utf8").replace(/```.*?```/gs, (code) =>
      code.replace(/[^\n]/g, ""),
    );
    for (const m of text.matchAll(/(\*\*?)(?! )([^*\n]+)\1/g)) {
      const words = (m[2] ?? "").replace(/\[([^\]]*)\]\([^)]*\)/g, "$1").replace(/\.$/, "");
      if (!words.includes(" → ") && (m[1] === "*" || !words.endsWith("…"))) continue;
      const line = text.slice(0, m.index).split("\n").length;
      yield { at: `${file}:${line}`, path: words.split(" → ").map((w) => w.trim()) };
    }
  }
}

/** Whether the pages say it. Of "Bring … here", both parts have to be there, near to each other. */
function says(pages: string, words: string): boolean {
  const w = words.replaceAll("’", "'").toLowerCase();
  if (pages.includes(w)) return true;
  const parts = w.split("…").filter((p) => p.trim());
  if (parts.length === 0 || !w.includes("…")) return false;
  const near = parts.map((p) => p.trim().replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join(".{1,120}?");
  return new RegExp(near).test(pages);
}

describe("the guides", () => {
  it("name only buttons and places that the pages have", () => {
    const pages = pagesText();
    const gone = [...steps()].flatMap(({ at, path }) =>
      path
        .filter((step) => !notOurs.includes(step) && !says(pages, step))
        .map((step) => `${at}: ${step}`),
    );
    expect(gone).toEqual([]);
  });

  it("begin a path with something that one can choose in the menu", () => {
    const menu = consoleNav(
      create(GetCurrentUserResponseSchema, {
        role: "owner",
        permissions: Object.values(Permission),
      }),
      create(GetInstallationResponseSchema, {
        setupFinished: true,
        features: ["customers", "resellers", "commerce", "support"],
      }),
      { ai: true },
    );
    const entries = menu.flatMap((g) => g.entries);
    const names = entries.map((e) => e.label);
    // A group in the menu is a word above its entries, and leads nowhere.
    const groups = menu.map((g) => g.label).filter((l) => l && !names.includes(l));
    const wrong = [...steps()].filter(({ path: [first = "", second] }) =>
      first === "Console" ? !names.includes(second ?? "") : groups.includes(first),
    );
    expect(wrong.map(({ at, path }) => `${at}: ${path.join(" → ")}`)).toEqual([]);
    // Where an entry has pages side by side, and the guide names one of a few words, it is one of them.
    const lost = [...steps()].filter(({ path: [first, second] }) => {
      const tabs = entries.find((e) => e.label === first)?.tabs;
      const elsewhere = entries.find(
        (e) => e.label !== first && e.tabs?.some((t) => t.label === second),
      );
      return tabs && elsewhere && !tabs.some((t) => t.label === second);
    });
    expect(lost.map(({ at, path }) => `${at}: ${path.join(" → ")}`)).toEqual([]);
  });
});
