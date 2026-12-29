// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { type Area, Level, type May, type ProgramKey, type ProgramOfOthers } from "@innkeeper/api";

/** How much a program may do in an area, as the page says it (ADR-0057). */
export const levelNames: Record<Level, string> = {
  [Level.UNSPECIFIED]: "Nothing",
  [Level.SEE]: "See",
  [Level.CHANGE]: "See and change",
  [Level.ALL]: "All",
};

/** The area of a program such as WHMCS that sells what runs here (ADR-0065). */
export const soldElsewhere = "elsewhere";

/** What a program may do, in a line, such as "DNS: see and change". */
export function whatItMay(may: May[], areas: Area[]): string {
  const said = areas.flatMap((a) => {
    const level = may.find((m) => m.area === a.id)?.level;
    return level ? [`${a.name}: ${levelNames[level].toLowerCase()}`] : [];
  });
  return said.length > 0 ? said.join(" · ") : "Nothing yet";
}

const threeMonths = 92 * 24 * 60 * 60 * 1000;

/** Whether nobody has used a key for so long that somebody should ask what it is for. */
export function isIdle(key: ProgramKey, now: Date): boolean {
  const last = key.usedAt ?? key.madeAt;
  return !!last && now.getTime() - timestampDate(last).getTime() > threeMonths;
}

/** Addresses and networks that somebody wrote, by lines, commas or blanks. */
export function readNetworks(text: string): string[] {
  return text.split(/[\s,;]+/).filter((x) => x !== "");
}

/** What is not in order with a program, for people. */
export function troubles(p: ProgramOfOthers, now: Date): string[] {
  return [
    ...(p.projectGone
      ? [`The project ${p.projectName} is gone, or somebody else's by now. It can do nothing.`]
      : []),
    ...(p.makerLeft
      ? [
          "Whoever made a key for it is not here any more, and may have kept it. Make a new key, and end the old one.",
        ]
      : []),
    ...(p.keys.length === 0 ? ["It has no key that is good, so it can do nothing."] : []),
    ...(p.keys.some((k) => isIdle(k, now))
      ? ["Nobody has used one of its keys for three months. If nobody needs it, end it."]
      : []),
  ];
}
