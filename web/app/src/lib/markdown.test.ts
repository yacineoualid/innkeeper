// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { blocks, inline } from "./markdown.ts";

const text = (s: string) =>
  inline(s)
    .map((t) => (t.kind === "text" ? t.text : `<${t.kind}>${t.text}</>`))
    .join("");

describe("inline", () => {
  it("knows code, strong and emphasised words", () => {
    expect(text("Run `ls -l *` and **stop** or *wait* or _go_.")).toBe(
      "Run <code>ls -l *</> and <strong>stop</> or <emphasis>wait</> or <emphasis>go</>.",
    );
    expect(text("snake_case_name, 2 * 3 * 4, **open")).toBe("snake_case_name, 2 * 3 * 4, **open");
  });

  it("makes links and pictures into text", () => {
    expect(text("See [the docs](https://evil.test/?d=secret).")).toBe(
      "See the docs (https://evil.test/?d=secret).",
    );
    expect(text("![x](https://evil.test/a.png?d=1) and [https://a.b](https://a.b)")).toBe(
      "x and https://a.b",
    );
    expect(text("**[a](javascript:alert)**")).toBe("<strong>a (javascript:alert)</>");
  });
});

describe("what the staff write", () => {
  const rich = (s: string) =>
    inline(s, true)
      .map((t) =>
        t.kind === "link"
          ? `<a ${t.to}>${t.text}</a>`
          : t.kind === "text"
            ? t.text
            : `<${t.kind}>${t.text}</>`,
      )
      .join("");

  it("has links to where they may lead", () => {
    expect(
      rich("See [the **docs**](https://a.test/x?y=1), [us](/store/help/a) or `[x](/y)`."),
    ).toBe(
      "See <a https://a.test/x?y=1>the docs</a>, <a /store/help/a>us</a> or <code>[x](/y)</>.",
    );
    expect(rich("[write](mailto:a@b.test) **now**")).toBe(
      "<a mailto:a@b.test>write</a> <strong>now</>",
    );
    for (const to of [
      "javascript:alert(1)",
      "JAVASCRIPT:x",
      "//evil.test",
      "/\\evil.test",
      "data:x",
    ]) {
      expect(rich(`[a](${to})`)).toBe(`a (${to})`);
    }
  });

  it("has pictures of ours, and headings of two kinds", () => {
    const id = "0190a3f4-0000-7000-8000-000000000001";
    expect(blocks(`## A\n\n### B\n![The page](picture:${id})\n\nText`, true)).toEqual([
      { kind: "heading", level: 2, text: [{ kind: "text", text: "A" }] },
      { kind: "heading", level: 3, text: [{ kind: "text", text: "B" }] },
      { kind: "picture", text: "The page", id },
      { kind: "paragraph", text: [{ kind: "text", text: "Text" }] },
    ]);
    // One from elsewhere is its text, and in an answer of a model each is.
    expect(blocks("![x](https://evil.test/a.png)", true)[0]).toEqual({
      kind: "paragraph",
      text: [{ kind: "text", text: "x" }],
    });
    expect(blocks(`![x](picture:${id})`)[0]?.kind).toBe("paragraph");
  });
});

describe("blocks", () => {
  it("splits an answer", () => {
    const got = blocks(
      "# Shop is slow\n\nThe log says\nso:\n\n1. Look\n   closer\n2. Then\n   - this\n   - that\n\n```bash\nls *\n\n# x\n```\n---\n> Done.\n* a\n* b",
    );
    expect(got.map((b) => b.kind)).toEqual([
      "heading",
      "paragraph",
      "list",
      "code",
      "paragraph",
      "list",
    ]);
    expect(got[1]).toEqual({
      kind: "paragraph",
      text: [{ kind: "text", text: "The log says so:" }],
    });
    const list = got[2];
    if (list?.kind !== "list") throw new Error("no list");
    expect(list.ordered).toBe(true);
    expect(list.items.map((i) => [i.depth, i.text.map((t) => t.text).join("")])).toEqual([
      [0, "Look closer"],
      [0, "Then"],
      [1, "this"],
      [1, "that"],
    ]);
    expect(got[3]).toEqual({ kind: "code", text: "ls *\n\n# x" });
  });

  it("shows what is there of an answer that still grows", () => {
    expect(blocks("```\nsudo ")).toEqual([{ kind: "code", text: "sudo " }]);
    expect(blocks("")).toEqual([]);
    expect(blocks("3. third")).toMatchObject([{ kind: "list", start: 3 }]);
  });

  it("keeps HTML as text", () => {
    expect(blocks("<img src=x onerror=alert(1)>")).toEqual([
      { kind: "paragraph", text: [{ kind: "text", text: "<img src=x onerror=alert(1)>" }] },
    ]);
  });
});
