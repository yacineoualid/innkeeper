// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { isClutter, zipOf } from "./zip.ts";

const file = (text: string, at = Date.UTC(2020, 4, 4, 3, 2, 10)) =>
  new File([text], "x", { lastModified: at });

describe("zipOf", () => {
  it("packs files with their paths, sums and times", async () => {
    const seen: number[] = [];
    const zip = await zipOf(
      [
        { path: "seite/index.html", file: file("<h1>Hallo</h1>") },
        { path: "seite/über uns.html", file: file("123456789") },
        { path: "seite/leer", file: file("", 0) },
      ],
      (n) => seen.push(n),
    );
    expect(seen).toEqual([1, 2, 3]);
    const all = new Uint8Array(await zip.arrayBuffer());
    const view = new DataView(all.buffer);
    // The end: three files, and where their list begins.
    const end = all.length - 22;
    expect(view.getUint32(end, true)).toBe(0x06054b50);
    expect(view.getUint16(end + 10, true)).toBe(3);
    let at = view.getUint32(end + 16, true);
    expect(at + view.getUint32(end + 12, true)).toBe(end);
    const out = [];
    for (let i = 0; i < 3; i++) {
      expect(view.getUint32(at, true)).toBe(0x02014b50);
      const size = view.getUint32(at + 24, true);
      const name = view.getUint16(at + 28, true);
      const extra = view.getUint16(at + 30, true);
      const head = view.getUint32(at + 42, true);
      const from = head + 30 + view.getUint16(head + 26, true) + view.getUint16(head + 28, true);
      out.push({
        name: new TextDecoder().decode(all.slice(at + 46, at + 46 + name)),
        text: new TextDecoder().decode(all.slice(from, from + size)),
        sum: view.getUint32(at + 16, true).toString(16),
        time: view.getUint32(at + 46 + name + 5, true),
      });
      at += 46 + name + extra;
    }
    expect(out).toEqual([
      {
        name: "seite/index.html",
        text: "<h1>Hallo</h1>",
        sum: expect.any(String),
        time: Date.UTC(2020, 4, 4, 3, 2, 10) / 1000,
      },
      // The sum that everybody checks theirs with.
      { name: "seite/über uns.html", text: "123456789", sum: "cbf43926", time: expect.any(Number) },
      { name: "seite/leer", text: "", sum: "0", time: 0 },
    ]);
  });

  it("stops when somebody thinks again", async () => {
    const stop = new AbortController();
    stop.abort();
    await expect(
      zipOf([{ path: "a", file: file("a") }], undefined, stop.signal),
    ).rejects.toMatchObject({ name: "AbortError" });
  });
});

describe("isClutter", () => {
  it("knows what nobody means to bring", () => {
    for (const p of ["a/.DS_Store", "Thumbs.db", "__MACOSX/a", "a/.git/HEAD", ".git/config"]) {
      expect(isClutter(p), p).toBe(true);
    }
    for (const p of ["a/.htaccess", ".github/x", "git/a", "index.html", ".env"]) {
      expect(isClutter(p), p).toBe(false);
    }
  });
});
