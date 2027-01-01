// SPDX-License-Identifier: AGPL-3.0-only

import {
  type ComparedMailbox,
  type ComparedPage,
  type ComparedSite,
  type Comparison,
  ComparisonState,
  ComparisonWord,
  type GetMoveResponse,
  type Move,
  MoveState,
  PageDifference,
  type PageSide,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { capital, inWords } from "./format.ts";
import { isSwitching } from "./switches.ts";

const words: Record<ComparisonWord, { label: string; tone: Tone }> = {
  [ComparisonWord.UNSPECIFIED]: { label: "Not compared", tone: "neutral" },
  [ComparisonWord.UNKNOWN]: { label: "Not there either", tone: "neutral" },
  [ComparisonWord.SAME]: { label: "The same", tone: "success" },
  [ComparisonWord.DIFFERENT]: { label: "Different", tone: "info" },
  [ComparisonWord.WORSE]: { label: "Worse here", tone: "danger" },
};

export const describeComparison = (w: ComparisonWord) =>
  words[w] ?? words[ComparisonWord.UNSPECIFIED];

/** Whether the server is at it, or will be. */
export const compares = (c: Comparison | undefined) =>
  c?.state === ComparisonState.WAITING || c?.state === ComparisonState.COMPARING;

/** Whether something is worse here, and nobody has said that it is all right. */
export const worseHere = (m: Pick<Move, "comparison"> | undefined) =>
  m?.comparison?.word === ComparisonWord.WORSE && !m.comparison.acceptedAt;

/** Whether a project can be compared with the account that it came from. */
export const canCompare = (m: Move | undefined) =>
  m !== undefined &&
  !m.projectRemoved &&
  // Once the old server leads here, its sites are ours.
  !m.switch?.here &&
  !isSwitching(m.switch) &&
  !compares(m.comparison) &&
  (m.state === MoveState.MOVED ||
    m.state === MoveState.LIVE ||
    (m.state === MoveState.WAITING && m.again));

/** How far it is. */
export function comparisonProgress(c: Comparison): string {
  if (c.state === ComparisonState.WAITING) return "It is compared as soon as its sites are there.";
  if (c.sites === 0) return "Its mailboxes are being compared.";
  return `${c.sitesDone} of ${c.sites} ${c.sites === 1 ? "site is" : "sites are"} compared.`;
}

const n = (x: number, one: string, many: string) =>
  `${x.toLocaleString("en-GB")} ${x === 1 ? one : many}`;

/** What is different about a page, as sentences. */
export function pageWords(p: ComparedPage): string[] {
  return p.differences.map((d) => {
    switch (d) {
      case PageDifference.NO_ANSWER:
        return p.here?.status
          ? `This server answers with the error ${p.here.status}.`
          : `This server shows nothing: ${p.here?.problem || "nobody answers"}.`;
      case PageDifference.PHP:
        return "PHP says that something is wrong, and visitors would read it.";
      case PageDifference.PARTS:
        return `${n(p.missing.length + p.missingMore, "picture, style or script is", "pictures, styles or scripts are")} missing.`;
      case PageDifference.LESS_TEXT:
        return `It has ${n(p.here?.words ?? 0, "word", "words")} here, and ${(p.old?.words ?? 0).toLocaleString("en-GB")} there.`;
      case PageDifference.TO:
        return p.here?.to
          ? `Visitors are sent to ${p.here.to}${p.old?.to ? `, and there to ${p.old.to}` : ""}.`
          : `The old server sends visitors to ${p.old?.to}.`;
      case PageDifference.TITLE:
        return "It has another title.";
      case PageDifference.TEXT:
        return "Some of its text is different.";
      case PageDifference.BETTER:
        return "It works here, and not on the old server.";
      default:
        return "Something is different.";
    }
  });
}

/** What a server answered, in short. */
export function sideWords(s: PageSide | undefined): string {
  if (!s?.status) return s?.problem ? `Nothing: ${s.problem}` : "Nothing";
  if (s.status >= 400) return `Error ${s.status}`;
  if (s.status >= 300) return `Leads to ${s.to}`;
  return [n(s.words, "word", "words"), s.to && `at ${s.to}`].filter(Boolean).join(", ");
}

/** Mailboxes that do not have the same number of messages on both servers. */
export const otherMailboxes = (boxes: readonly ComparedMailbox[]) =>
  boxes.filter((b) => b.problem !== "" || b.messages !== b.oldMessages);

export const mailboxCompared = (b: ComparedMailbox) =>
  b.problem ||
  `${n(Number(b.messages), "message", "messages")} here, and ${b.oldMessages.toLocaleString("en-GB")} there.`;

/** The pages that are worse here than on the old server, with where they are. */
export const worsePages = (sites: readonly ComparedSite[]) =>
  sites.flatMap((s) =>
    s.pages.filter((p) => p.word === ComparisonWord.WORSE).map((page) => ({ host: s.host, page })),
  );

/** What came of the look at both servers, such as "22 of 24 pages are the same"; empty if there is nothing yet. */
export function comparedWords(
  d: Pick<GetMoveResponse, "move" | "comparedSites" | "comparedMailboxes">,
): string {
  const c = d.move?.comparison;
  if (!c || c.word === ComparisonWord.UNSPECIFIED) return "";
  const all = d.comparedSites.reduce((sum, s) => sum + s.pages.length, 0);
  const same = d.comparedSites.reduce(
    (sum, s) => sum + s.pages.filter((p) => p.word === ComparisonWord.SAME).length,
    0,
  );
  if (all === 0) return describeComparison(c.word).label;
  return same === all ? `All ${all} pages are the same` : `${same} of ${all} pages are the same`;
}

/** What is worse here, in a sentence for the lamp. */
export function worseWords(
  d: Pick<GetMoveResponse, "comparedSites" | "comparedMailboxes">,
): string {
  const worse = worsePages(d.comparedSites).length;
  const all = d.comparedSites.reduce((sum, s) => sum + s.pages.length, 0);
  if (worse > 0)
    return `${capital(inWords(worse))} of ${all} ${all === 1 ? "page" : "pages"} ${worse === 1 ? "is" : "are"} worse here`;
  return otherMailboxes(d.comparedMailboxes).length > 0
    ? "Not all of its mail is here"
    : "Something is worse here";
}
