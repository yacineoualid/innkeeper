// SPDX-License-Identifier: AGPL-3.0-only

import { type EventType, type Hook, HookStop } from "@innkeeper/api";
import { formatTime } from "./format.ts";

/** What events are about, by the word before the dot in their type (ADR-0057). */
const groups: [string, string[]][] = [
  ["Customers", ["customer"]],
  ["Projects and sites", ["project", "site"]],
  ["Orders", ["order"]],
  ["What customers have", ["subscription"]],
  ["Bills and payments", ["bill", "credit_note", "payment", "refund"]],
  ["Domains", ["domain"]],
  ["Tickets", ["ticket"]],
  ["Backups and alerts", ["backup", "alert"]],
];

/** The types of events in groups, as people look for them. What nobody thought of comes last. */
export function grouped(types: EventType[]): [string, EventType[]][] {
  const of = (t: EventType) => t.id.split(".")[0] ?? "";
  const known = groups.flatMap(([, words]) => words);
  return [
    ...groups.map(([name, words]): [string, EventType[]] => [
      name,
      types.filter((t) => words.includes(of(t))),
    ]),
    ["Others", types.filter((t) => !known.includes(of(t)))] as [string, EventType[]],
  ].filter(([, list]) => list.length > 0);
}

/** How it is with a webhook, for its line in the list. */
export function howItIs(h: Hook): {
  tone: "success" | "warning" | "danger" | "neutral";
  text: string;
} {
  switch (h.stop) {
    case HookStop.STAFF:
      return { tone: "neutral", text: "Stopped" };
    case HookStop.FAILED:
      return { tone: "danger", text: "Stopped: nothing arrived for five days" };
    case HookStop.GONE:
      return { tone: "danger", text: "Stopped: it said that it is gone" };
  }
  if (h.failingSince) return { tone: "warning", text: `Fails since ${formatTime(h.failingSince)}` };
  return h.workedAt
    ? { tone: "success", text: "Works" }
    : { tone: "neutral", text: "Not tried yet" };
}
