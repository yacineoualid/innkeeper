// SPDX-License-Identifier: Apache-2.0

import { createHash } from "node:crypto";
import { describe, expect, it } from "vitest";
import { qrCode } from "./qr.ts";

// What another program (qrcode 8 for Python) draws for the same text with the same mask.
const theirs: [text: string, size: number, print: string][] = [
  ["a", 21, "e8ab680854e4019c4ac89bd0e19dfe1f"],
  ["https://autoconfig.annas-tulips.example/", 29, "d96174649591d54af9cabc238eff2688"],
  ["x".repeat(120), 45, "b91b7e904d3e58a975798fdfb7444272"],
  [
    "https://autoconfig.a-domain-with-a-rather-long-name-for-a-flower-shop.example/?address=somebody.with.a.long.name%40a-domain-with-a-rather-long-name-for-a-flower-shop.example",
    53,
    "74486688a397119c712753a5c0026bfd",
  ],
  ["x".repeat(213), 57, "f8a692e420006d88c10e55f6fb2f048c"],
];

describe("qrCode", () => {
  it.each(theirs)("draws %s as others do", (text, size, print) => {
    const rows = qrCode(text).map((row) => row.map((dark) => (dark ? "1" : "0")).join(""));
    expect(rows).toHaveLength(size);
    expect(createHash("sha256").update(rows.join("\n")).digest("hex").slice(0, 32)).toBe(print);
  });

  it("does not draw what does not fit", () => {
    expect(() => qrCode("x".repeat(214))).toThrow("too long");
  });
});
