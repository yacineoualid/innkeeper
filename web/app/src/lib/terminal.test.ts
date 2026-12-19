// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { inputQueue, maxInputBytes, terminalTheme } from "./terminal.ts";

const bytes = (s: string) => new TextEncoder().encode(s);
const text = (b: Uint8Array) => new TextDecoder().decode(b);

describe("inputQueue", () => {
  it("waits for the session, then sends in order, one call at a time", async () => {
    const sent: string[] = [];
    let inFlight = 0;
    let most = 0;
    const release: (() => void)[] = [];
    const q = inputQueue(
      (d) =>
        new Promise<void>((resolve) => {
          inFlight++;
          most = Math.max(most, inFlight);
          sent.push(text(d));
          release.push(() => {
            inFlight--;
            resolve();
          });
        }),
      () => {},
    );
    q.push(bytes("e"));
    q.push(bytes("c"));
    expect(sent).toEqual([]);
    q.start();
    expect(sent).toEqual(["ec"]);
    // Typed while the first call is on its way: one call after it.
    q.push(bytes("h"));
    q.push(bytes("o"));
    release.shift()?.();
    await new Promise((r) => setTimeout(r));
    expect(sent).toEqual(["ec", "ho"]);
    release.shift()?.();
    expect(most).toBe(1);
  });

  it("cuts large pastes, and stops after a failure", async () => {
    const sizes: number[] = [];
    const errors: unknown[] = [];
    const q = inputQueue(
      async (d) => {
        sizes.push(d.length);
      },
      (e) => errors.push(e),
    );
    q.start();
    q.push(new Uint8Array(maxInputBytes * 2 + 5));
    await new Promise((r) => setTimeout(r));
    expect(sizes).toEqual([maxInputBytes, maxInputBytes, 5]);

    const failing = inputQueue(
      async () => {
        throw new Error("gone");
      },
      (e) => errors.push(e),
    );
    failing.start();
    failing.push(bytes("a"));
    await new Promise((r) => setTimeout(r));
    failing.push(bytes("b"));
    await new Promise((r) => setTimeout(r));
    expect(errors).toHaveLength(1);
  });
});

describe("terminalTheme", () => {
  it("takes the theme's roles", () => {
    const style = {
      getPropertyValue: (n: string) =>
        ({ "--color-raised": " #111 ", "--color-fg": "#eee" })[n] ?? "",
    };
    expect(terminalTheme(style)).toMatchObject({
      background: "#111",
      foreground: "#eee",
      cursor: undefined,
    });
  });
});
