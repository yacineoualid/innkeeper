// SPDX-License-Identifier: AGPL-3.0-only

import { House } from "lucide-react";
import { describe, expect, it } from "vitest";
import { type Entry, fitOf, marksOf, plain, sortFound, wordsOf } from "./find.tsx";

const entry = (kind: Entry["kind"], label: string, more: Partial<Entry> = {}): Entry => ({
  id: `${kind} ${label}`,
  kind,
  label,
  icon: House,
  ...more,
});

describe("what somebody types", () => {
  it("is made alike", () => {
    expect(plain("Café LUMEN Straße Øystein Œuvre ŁÓDŹ Ünal ΑΘΉΝΑ Москва ĐORĐE")).toBe(
      "cafe lumen strasse oystein oeuvre lodz unal αθηνα москва dorde",
    );
    expect(wordsOf("How do I add a mailbox?")).toEqual(["add", "mailbox"]);
    expect(wordsOf("  “the shop” ")).toEqual(["shop"]);
    expect(wordsOf("to")).toEqual(["to"]);
    expect(wordsOf(" ")).toEqual([]);
  });

  it("fits a name better than another word for it", () => {
    expect(fitOf(["mailbox"], "Add a mailbox")).toBe(0);
    expect(fitOf(["mail"], "Add a mailbox")).toBe(1);
    expect(fitOf(["box", "add"], "Add a mailbox")).toBe(3);
    expect(fitOf(["restore"], "Take shop back", "restore undo")).toBe(2);
    expect(fitOf(["shop", "undo"], "Take shop back", "restore undo")).toBe(2);
    expect(fitOf(["invoice"], "Add a mailbox")).toBeUndefined();
    expect(fitOf(["c++("], "Add")).toBeUndefined();
  });

  it("is marked in the name, also where that has accents", () => {
    const marked = (words: string[], label: string) =>
      marksOf(words, label).map(([a, b]) => label.slice(a, b));
    expect(marked(["mail"], "An email, or mail")).toEqual(["mail"]);
    expect(marksOf(["mail"], "An email, or mail")).toEqual([[13, 17]]);
    expect(marked(["cafe", "lum"], "Café Lumen")).toEqual(["Café", "Lum"]);
    expect(marked(["cafe"], "Cafe\u0301 Lumen")).toEqual(["Cafe\u0301"]);
    expect(marked(["strass"], "Die Straße")).toEqual(["Straß"]);
    expect(marked(["tulip", "lips"], "Tulips")).toEqual(["Tulips"]);
    expect(marked(["nothing"], "Tulips")).toEqual([]);
  });
});

describe("what fits", () => {
  const known = [
    entry("Do", "Add a mailbox"),
    entry("Do", "Give another card", { words: "bill pay" }),
    entry("Go to", "Email", { words: "mail" }),
    entry("Go to", "Bills"),
    entry("Read", "Mail on phones"),
  ];
  const labels = (typed: string, found: Entry[] = []) =>
    sortFound(wordsOf(typed), known, found).map(([kind, l]) => [kind, ...l.map((e) => e.label)]);

  it("stands in groups, first the one with the best of them", () => {
    expect(labels("mail")).toEqual([
      ["Do", "Add a mailbox"],
      ["Go to", "Email"],
      ["Read", "Mail on phones"],
    ]);
    expect(labels("phones")).toEqual([["Read", "Mail on phones"]]);
    expect(labels("bills")).toEqual([["Go to", "Bills"]]);
    expect(labels("bill")).toEqual([
      ["Go to", "Bills"],
      ["Do", "Give another card"],
    ]);
    expect(labels("nothing")).toEqual([]);
  });

  it("has what the server found below what was there before", () => {
    const orders = entry("Go to", "orders@tulips.example", { fit: 0 });
    expect(labels("mailbox")).toEqual([["Do", "Add a mailbox"]]);
    expect(labels("mailbox", [orders])).toEqual([
      ["Do", "Add a mailbox"],
      ["Go to", "orders@tulips.example"],
    ]);
    expect(labels("bill", [entry("Go to", "INV-1", { fit: 0 })])[0]).toEqual([
      "Go to",
      "Bills",
      "INV-1",
    ]);
  });

  it("counts the middle of a word only if there is nothing better", () => {
    expect(labels("ail")).toEqual([
      ["Do", "Add a mailbox"],
      ["Go to", "Email"],
      ["Read", "Mail on phones"],
    ]);
    expect(labels("ail", [entry("Go to", "ail.example", { fit: 0 })])).toEqual([
      ["Go to", "ail.example"],
    ]);
  });
});
