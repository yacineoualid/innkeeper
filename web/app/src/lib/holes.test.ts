// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import {
  WordPressHoleGrade as Grade,
  WordPressHoleUse as Use,
  WordPressHoleUser as User,
  WordPressHoleSchema,
  WordPressHolesSchema,
  WordPressSchema,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { holeText, partsWithHoles, whatCloses, worstText } from "./holes.ts";

const hole = (h: MessageInitShape<typeof WordPressHoleSchema>) => ({ cve: "CVE-2026-1", ...h });
const some = (grade: Grade, more: MessageInitShape<typeof WordPressHolesSchema> = {}) => ({
  grade,
  holes: [hole({ grade, who: User.ANYONE, what: Use.DATABASE })],
  ...more,
});

describe("known holes", () => {
  it("says what somebody can do", () => {
    const says = (h: MessageInitShape<typeof WordPressHoleSchema>) =>
      holeText(create(WordPressHoleSchema, h));
    expect(says(hole({ who: User.ANYONE, what: Use.DATABASE }))).toBe(
      "Anybody can read the database.",
    );
    expect(says(hole({ who: User.ACCOUNT, what: Use.RIGHTS }))).toBe(
      "Whoever has an account, such as a customer, can do what only others may.",
    );
    expect(says(hole({ who: User.ANYONE, what: Use.TRICKS, click: true }))).toBe(
      "Anybody can trick somebody who is signed in into doing something, with a link.",
    );
    expect(says(hole({ who: User.ANYONE, what: Use.SCRIPTS, click: true }))).toBe(
      "Anybody can put scripts into its pages, if somebody opens a link or a page for them.",
    );
    expect(says(hole({}))).toBe("Somebody can do more than they should.");
    expect(says({})).toBe("WordPress.org says that this version has a hole.");
  });

  it("says how many more there are", () => {
    const n = (count: number, used = false) =>
      worstText(
        create(WordPressHolesSchema, {
          holes: Array.from({ length: count }, () =>
            hole({ who: User.ANYONE, what: Use.RUNS, used }),
          ),
        }),
      );
    expect(n(0)).toBe("");
    expect(n(1)).toBe("Anybody can run programs of their own in the site.");
    expect(n(2)).toMatch(/There is one more\.$/);
    expect(n(4, true)).toMatch(/It is known that this is being used\. There are 3 more\.$/);
  });

  it("has the worst part first, and what closes it", () => {
    const wp = create(WordPressSchema, {
      version: "7.1",
      newVersion: "7.2",
      holes: some(Grade.SOON, { updateCloses: true }),
      plugins: [
        { name: "a", title: "A", version: "1", active: true },
        { name: "b", version: "2", active: true, gone: true, holes: some(Grade.NOW) },
        { name: "c", title: "C", version: "3", holes: some(Grade.BETTER) },
        {
          name: "d",
          title: "D",
          version: "4",
          newVersion: "5",
          active: true,
          holes: some(Grade.NOW),
        },
      ],
      themes: [{ name: "t", title: "T", version: "1", holes: some(Grade.SOON) }],
    });
    const parts = partsWithHoles(wp);
    expect(parts.map((p) => `${p.id} ${p.title} ${p.off}`)).toEqual([
      "plugin:b b false",
      "plugin:d D false",
      "core WordPress false",
      "theme:t T false",
      "plugin:c C true",
    ]);
    expect(parts.map(whatCloses)).toEqual([
      "WordPress.org has taken it away, so no update will come.",
      "Version 5 does not close everything.",
      "Version 7.2 closes it.",
      "No update closes it yet.",
      "No update closes it yet.",
    ]);
  });
});
