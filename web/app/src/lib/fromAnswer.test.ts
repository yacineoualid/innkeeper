// SPDX-License-Identifier: AGPL-3.0-only

import { Mail } from "lucide-react";
import { expect, it } from "vitest";
import type { Entry } from "./find.tsx";
import { namedIn } from "./fromAnswer.ts";

const all = [
  "Add a site",
  "Add a site for a friend",
  "Add a mailbox",
  "Give another card",
  "Email",
].map((label): Entry => ({ id: label, kind: "Do", label, icon: Mail, to: "/x" }));
const named = (...texts: string[]) => namedIn(texts, all).map((e) => e.label);

it("finds what an answer names, however it is written", () => {
  expect(named("Choose “Add a site”.")).toEqual(["Add a site"]);
  expect(named("First *add a  mailbox*, then: ADD A SITE!")).toEqual([
    "Add a mailbox",
    "Add a site",
  ]);
  expect(named("Nothing of it")).toEqual([]);
});

it("takes no single word, no part of a word, and no part of another name", () => {
  expect(named("Look under Email.")).toEqual([]);
  expect(named("You add a sitemap there.")).toEqual([]);
  expect(named("Use Add a site for a friend.")).toEqual(["Add a site for a friend"]);
});

it("begins with the latest answer, and names three at most", () => {
  expect(named("Add a site", "Give another card")).toEqual(["Give another card", "Add a site"]);
  expect(
    named("Add a site for a friend", "Give another card, add a mailbox", "add a site"),
  ).toEqual(["Add a site", "Give another card", "Add a mailbox"]);
});
