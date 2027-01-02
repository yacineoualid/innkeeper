// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import {
  WordPressChangeKind as Kind,
  WordPressChangeState as State,
  WordPressChangeSchema,
  WordPressSinceSchema,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  changeGroups,
  changeName,
  changeText,
  isChosenFirst,
  listed,
  paymentsText,
  sinceText,
} from "./siteCopies.ts";

const change = (c: MessageInitShape<typeof WordPressChangeSchema>) =>
  create(WordPressChangeSchema, { state: State.CHANGED, ...c });

describe("copies of a site", () => {
  it("counts what the live site has got since", () => {
    const since = (s: MessageInitShape<typeof WordPressSinceSchema>) =>
      sinceText(create(WordPressSinceSchema, s));
    expect(since({ orders: 3, comments: 12 })).toBe("3 orders and 12 comments");
    expect(since({ orders: 1, comments: 1, people: 1, posts: 2 })).toBe(
      "1 order, 1 comment, 1 person with an account and 2 changed pages",
    );
    expect(since({})).toBe("");
    expect(sinceText(undefined)).toBe("");
    expect(listed(["a"])).toBe("a");
  });

  it("calls things what people call them", () => {
    const plugin = { kind: Kind.PLUGIN, title: "WooCommerce", count: 4 };
    for (const [c, name, text] of [
      [{ ...plugin, fromVersion: "1", toVersion: "2" }, "WooCommerce (plugin)", "1 to 2"],
      [
        { ...plugin, state: State.ADDED, toVersion: "2", turnedOn: true },
        "WooCommerce (plugin)",
        "new, turned on",
      ],
      [{ ...plugin, count: 0, turnedOff: true }, "WooCommerce (plugin)", "turned off"],
      [{ ...plugin, state: State.REMOVED }, "WooCommerce (plugin)", "removed"],
      [
        { kind: Kind.THEME, title: "Meadow", count: 1, fromVersion: "1", toVersion: "1" },
        "Meadow (theme)",
        "changed",
      ],
      [{ kind: Kind.POST, title: "Home", type: "page" }, "Home (page)", "changed"],
      [
        { kind: Kind.POST, type: "my_event", state: State.ADDED },
        "Without a title (my event)",
        "new",
      ],
      [
        { kind: Kind.PICTURES, count: 1, state: State.ADDED },
        "Pictures and other uploads",
        "1 file",
      ],
      [
        { kind: Kind.SETTINGS, count: 3 },
        "Other settings, of WordPress and of plugins",
        "3 settings",
      ],
      [{ kind: Kind.FILES, title: "landing", count: 2 }, "Files in landing", "changed"],
      [{ kind: Kind.TABLE, title: "acme", count: 2 }, "What a plugin keeps in acme", "changed"],
      [{ kind: Kind.CORE, count: 2 }, "WordPress", "changed"],
    ] as const) {
      expect(changeName(change(c))).toBe(name);
      expect(changeText(change(c)), name).toBe(text);
    }
  });

  it("chooses what was worked on, and nothing that was changed on both sides", () => {
    for (const kind of [Kind.CORE, Kind.PLUGIN, Kind.POST, Kind.PICTURES, Kind.LOOK]) {
      expect(isChosenFirst(change({ kind }))).toBe(true);
      expect(isChosenFirst(change({ kind, liveChanged: true }))).toBe(false);
    }
    for (const kind of [Kind.SETTINGS, Kind.FILES, Kind.TABLE]) {
      expect(isChosenFirst(change({ kind }))).toBe(false);
    }
    // Each kind has its place, once.
    const all = changeGroups.flatMap((g) => [...g.kinds] as Kind[]).sort((a, b) => a - b);
    expect(all).toEqual(Object.values(Kind).filter((k) => typeof k === "number"));
  });

  it("says what holds money back", () => {
    expect(paymentsText(["Stripe", "PayPal"], ["Acme"])).toEqual([
      "Stripe and PayPal are in test mode.",
      "It does not offer Acme: we do not know how to try that without real money.",
    ]);
    expect(paymentsText([], [])).toEqual([]);
  });
});
