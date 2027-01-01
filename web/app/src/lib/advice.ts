// SPDX-License-Identifier: AGPL-3.0-only

import { type Advice, AdviceGrade, type ExplainedAdvice } from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { capital, inWords } from "./format.ts";
import { linkOf } from "./needs.ts";

const grades: Record<AdviceGrade, { label: string; tone: Tone }> = {
  [AdviceGrade.UNSPECIFIED]: { label: "Look at it", tone: "neutral" },
  [AdviceGrade.NOW]: { label: "Now", tone: "danger" },
  [AdviceGrade.SOON]: { label: "Soon", tone: "warning" },
  [AdviceGrade.BETTER]: { label: "Better", tone: "neutral" },
};

export const describeGrade = (g: AdviceGrade) => grades[g] ?? grades[AdviceGrade.UNSPECIFIED];

/** How much there is to do, in a sentence or two. */
export function howAdviceIs(open: readonly Advice[]): string {
  const of = (g: AdviceGrade) => open.filter((a) => a.grade === g).length;
  const [now, soon] = [of(AdviceGrade.NOW), of(AdviceGrade.SOON)];
  const better = open.length - now - soon;
  const said = [
    now > 0 && `${capital(inWords(now))} ${now === 1 ? "thing" : "things"} cannot wait.`,
    soon > 0 &&
      `${capital(inWords(soon))} ${now === 0 ? (soon === 1 ? "thing " : "things ") : ""}should be done soon.`,
    better > 0 &&
      `${capital(inWords(better))} ${now + soon === 0 ? (better === 1 ? "thing " : "things ") : ""}would be better.`,
  ].filter(Boolean);
  return said.join(" ") || "All that Innkeeper looks at is as it should be.";
}

/** What the button for an entry says: where it leads. */
export function wayTo(a: Advice): string {
  if (a.projectName) return `Go to ${a.projectName}`;
  if (a.serverName) return `Go to ${a.serverName}`;
  switch (linkOf(a.link).to) {
    case "/console/settings":
      return "Open the settings";
    case "/console/updates":
      return "See the update";
    case "/console/account":
      return "Open your account";
    case "/console/brands":
      return "Look at the brands";
    default:
      return "Go there";
  }
}

/** What the entries are about, for choosing among many. */
export type Of = "all" | "own" | "servers" | "projects";

export const isOf = (a: Advice, of: Of) =>
  of === "all" ||
  (of === "projects"
    ? a.projectId !== ""
    : of === "servers"
      ? a.projectId === "" && a.serverName !== ""
      : a.projectId === "" && a.serverName === "");

/** Those that are open, in the order in which the model put them, if it did, and what it says of each. */
export function inOrder(advice: readonly Advice[], explained: ExplainedAdvice | undefined) {
  const place = new Map(explained?.entries.map((e, i) => [e.adviceId, { at: i, why: e.why }]));
  const last = place.size;
  return advice
    .filter((a) => !a.putAway)
    .toSorted((a, b) => (place.get(a.id)?.at ?? last) - (place.get(b.id)?.at ?? last))
    .map((a) => ({ advice: a, here: place.get(a.id)?.why ?? "" }));
}
