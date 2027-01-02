// SPDX-License-Identifier: AGPL-3.0-only

import {
  WordPressHoleGrade as Grade,
  WordPressTriedKind as Kind,
  WordPressHoleUse as Use,
  WordPressHoleUser as User,
  type WordPress,
  type WordPressHole,
  type WordPressHoles,
  type WordPressPart,
} from "@innkeeper/api";

/** Known holes in WordPress (ADR-0089), in words. */

const who: Record<User, string> = {
  [User.UNSPECIFIED]: "Somebody",
  [User.ANYONE]: "Anybody",
  [User.ACCOUNT]: "Whoever has an account, such as a customer,",
  [User.WRITER]: "Whoever may write in the site",
  [User.LOGIN]: "Whoever has an account",
  [User.ADMINISTRATOR]: "An administrator",
};

const what: Record<Use, string> = {
  [Use.UNSPECIFIED]: "do more than they should",
  [Use.RUNS]: "run programs of their own in the site",
  [Use.TAKES]: "get in as somebody else, or get more rights",
  [Use.DATABASE]: "read the database",
  [Use.FILES]: "get at its files",
  [Use.SCRIPTS]: "put scripts into its pages",
  [Use.RIGHTS]: "do what only others may",
  [Use.SEES]: "see what is not for them",
  [Use.TRICKS]: "trick somebody who is signed in into doing something",
  [Use.CALLS]: "have the server ask others for them",
  [Use.LEADS]: "lead visitors elsewhere",
};

/** What somebody can do with a hole, as a sentence. */
export function holeText(h: WordPressHole): string {
  if (!h.cve) return "WordPress.org says that this version has a hole.";
  const click =
    h.what === Use.TRICKS
      ? ", with a link"
      : h.click
        ? ", if somebody opens a link or a page for them"
        : "";
  return `${who[h.who]} can ${what[h.what]}${click}.`;
}

/** Where those who found it say more. */
export const holeLink = (h: WordPressHole) => `https://www.cve.org/CVERecord?id=${h.cve}`;

/** The worst hole as a sentence, with how many more there are. */
export function worstText(holes: WordPressHoles): string {
  const [first, ...more] = holes.holes;
  if (!first) return "";
  return [
    holeText(first),
    first.used && "It is known that this is being used.",
    more.length === 1 && "There is one more.",
    more.length > 1 && `There are ${more.length} more.`,
  ]
    .filter(Boolean)
    .join(" ");
}

/** WordPress itself, a plugin or a theme with known holes. */
export interface HolePart {
  /** As among the updates (wordpress.ts). */
  id: string;
  kind: Kind;
  name: string;
  title: string;
  version: string;
  newVersion: string;
  holes: WordPressHoles;
  off: boolean;
  gone: boolean;
}

/** All parts of a site's WordPress with known holes, the worst first. */
export function partsWithHoles(wp: WordPress): HolePart[] {
  const out: HolePart[] = [];
  if (wp.holes)
    out.push({
      ...{ id: "core", kind: Kind.CORE, name: "", title: "WordPress", version: wp.version },
      ...{ newVersion: wp.newVersion, holes: wp.holes, off: false, gone: false },
    });
  for (const [kind, list] of [
    [Kind.PLUGIN, wp.plugins],
    [Kind.THEME, wp.themes],
  ] as const)
    for (const e of list)
      if (e.holes)
        out.push({
          ...{ id: `${kind === Kind.PLUGIN ? "plugin" : "theme"}:${e.name}`, kind, name: e.name },
          ...{ title: e.title || e.name, version: e.version, newVersion: e.newVersion },
          // A theme that is not on is there to choose, and its files are as they are.
          ...{ holes: e.holes, off: kind === Kind.PLUGIN && !e.active, gone: e.gone },
        });
  return out.sort((a, b) => b.holes.grade - a.holes.grade);
}

/** The same of a site in the list of all. */
export const partsOf = (parts: WordPressPart[]): HolePart[] =>
  parts.flatMap((p) =>
    p.holes ? [{ ...p, id: `${p.kind}:${p.name}`, title: p.title || p.name, holes: p.holes }] : [],
  );

/** What closes the holes of a part, or that nothing does yet. */
export function whatCloses(p: HolePart): string {
  const all = p.holes.holes.length > 1 ? "closes all of them" : "closes it";
  if (p.holes.updateCloses) return `Version ${p.newVersion} ${all}.`;
  if (p.gone) return "WordPress.org has taken it away, so no update will come.";
  return p.newVersion
    ? `Version ${p.newVersion} does not close everything.`
    : "No update closes it yet.";
}

export const gradeText: Record<Grade, string> = {
  [Grade.UNSPECIFIED]: "No known holes",
  [Grade.BETTER]: "Small holes",
  [Grade.SOON]: "Has holes",
  [Grade.NOW]: "A hole that anybody can use",
};
