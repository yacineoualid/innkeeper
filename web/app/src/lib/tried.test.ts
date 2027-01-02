// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  WordPressFaultKind as Fault,
  WordPressTriedKind as Kind,
  WordPressTryOutcome as Outcome,
  ReadWordPressTryResponseSchema,
  WordPressTriedState as State,
  WordPressFaultSchema,
  WordPressTriedUpdateSchema,
  WordPressTrySchema,
  WordPressTryState,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  describeTry,
  faultText,
  pathsIn,
  triedIsNews,
  tryRuns,
  trySteps,
  updateIdOf,
  whyHeld,
} from "./tried.ts";

const now = Date.parse("2027-01-02T12:00:00Z");
const tried = (t: MessageInitShape<typeof WordPressTrySchema>) =>
  create(WordPressTrySchema, {
    state: WordPressTryState.ENDED,
    endedAt: timestampFromDate(new Date(now - 60_000)),
    ...t,
  });
const good = { kind: Kind.CORE, title: "WordPress", state: State.GOOD };
const worse = {
  kind: Kind.PLUGIN,
  name: "woocommerce",
  title: "WooCommerce",
  state: State.WORSE,
  worse: [{ path: "/checkout/", title: "", faults: [{ kind: Fault.PAYS, names: ["stripe"] }] }],
};

describe("updates that are tried", () => {
  it("says what was worse", () => {
    for (const [f, text] of [
      [{ kind: Fault.FAILS, was: 200, is: 500 }, "answers with the error 500"],
      [{ kind: Fault.FAILS, names: ["the page is empty"] }, "does not work: the page is empty"],
      [{ kind: Fault.LEADS, names: ["/login/"] }, "leads to /login/"],
      [{ kind: Fault.SAYS, names: ["Warning: x"] }, "shows an error of PHP: Warning: x"],
      [
        { kind: Fault.RAW, names: ["form", "map"] },
        "shows [form], [map] in place of what belongs there",
      ],
      [{ kind: Fault.FIELDS, names: ["a", "b"] }, "lacks what one can fill in or press: a and b"],
      [{ kind: Fault.PAYS, names: ["stripe"] }, "no longer offers to pay with stripe"],
      [{ kind: Fault.PARTS, names: ["/a.css"] }, "lacks the files /a.css"],
      [{ kind: Fault.PARTS, was: 3 }, "has no style any more"],
      [{ kind: Fault.WORDS, was: 40, is: 10 }, "has lost 30 of its 40 lines"],
      [{ kind: Fault.TITLE }, "has no title any more"],
      [{}, "is worse"],
    ] as const) {
      expect(
        faultText(
          create(WordPressFaultSchema, { ...f, names: [...("names" in f ? f.names : [])] }),
        ),
      ).toBe(text);
    }
    expect(whyHeld(create(WordPressTriedUpdateSchema, worse))).toEqual([
      "With it, the page /checkout/ no longer offers to pay with stripe.",
    ]);
    expect(whyHeld(create(WordPressTriedUpdateSchema, { state: State.FAILED }))).toEqual([
      "It could not be updated.",
    ]);
  });

  it("knows an update among those that there are", () => {
    expect(updateIdOf(create(WordPressTriedUpdateSchema, good))).toBe("core");
    expect(updateIdOf(create(WordPressTriedUpdateSchema, worse))).toBe("plugin:woocommerce");
  });

  it("has a title for each end", () => {
    const title = (outcome: Outcome, ...updates: (typeof good | typeof worse)[]) =>
      describeTry(tried({ outcome, updates }), "shop");
    expect(title(Outcome.UPDATED, good)).toEqual({
      tone: "success",
      title: "shop is up to date, and works",
    });
    expect(title(Outcome.UPDATED, good, worse).title).toBe("One update stayed out");
    expect(title(Outcome.UPDATED, worse, worse).title).toBe("2 updates stayed out");
    expect(title(Outcome.HELD, worse).title).toBe("shop stays as it is");
    expect(title(Outcome.PUT_BACK, good).title).toBe("All was well on the copy, but not on shop");
    expect(title(Outcome.STOPPED).tone).toBe("info");
    expect(title(Outcome.FAILED).tone).toBe("danger");
  });

  it("is news for a day, or while something waits", () => {
    const news = (t: MessageInitShape<typeof WordPressTrySchema>, later = 0) =>
      triedIsNews(create(ReadWordPressTryResponseSchema, { last: tried(t) }), now + later);
    const week = 7 * 24 * 60 * 60_000;
    expect(news({ outcome: Outcome.UPDATED, updates: [good] })).toBe(true);
    expect(news({ outcome: Outcome.UPDATED, updates: [good] }, week)).toBe(false);
    expect(news({ outcome: Outcome.HELD, updates: [worse] }, week)).toBe(true);
    expect(news({ outcome: Outcome.HELD, updates: [worse], settled: true }, week)).toBe(false);
    expect(news({ outcome: Outcome.STOPPED, updates: [worse] })).toBe(false);
    expect(news({ state: WordPressTryState.TRYING, endedAt: undefined })).toBe(false);
    expect(triedIsNews(undefined)).toBe(false);
  });

  it("shows how far it is", () => {
    const at = (state: WordPressTryState) => trySteps(tried({ state }), "shop").at;
    expect(
      [WordPressTryState.COPYING, WordPressTryState.TRYING, WordPressTryState.UPDATING].map(at),
    ).toEqual([0, 1, 2]);
    expect(tryRuns(tried({}))).toBe(false);
    expect(tryRuns(tried({ state: WordPressTryState.COPYING }))).toBe(true);
    expect(tryRuns(undefined)).toBe(false);
  });

  it("reads paths from lines", () => {
    expect(pathsIn(" /offers/ \n\n/a/")).toEqual(["/offers/", "/a/"]);
  });
});
