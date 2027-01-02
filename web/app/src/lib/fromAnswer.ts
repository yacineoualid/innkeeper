// SPDX-License-Identifier: AGPL-3.0-only

import type { Entry } from "./find.tsx";

/** A name of one word, such as "Email", is in too many sentences that are about something else. */
const isName = (label: string) => label.includes(" ");

const plain = (text: string) => ` ${text.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, " ")} `;

/** What of all that somebody can do here is named in what their host has written, the latest first. */
export function namedIn(texts: readonly string[], all: readonly Entry[], most = 3): Entry[] {
  const found: Entry[] = [];
  for (const text of [...texts].reverse().map(plain)) {
    const here = all
      .filter((e) => isName(e.label) && !found.includes(e))
      .map((e) => ({ e, at: text.indexOf(plain(e.label)) }))
      .filter(({ at }) => at >= 0)
      .sort((a, b) => a.at - b.at)
      .map(({ e }) => e);
    // "Add a site" is a part of "Add a site for a friend", if there were both.
    found.push(
      ...here.filter((e) => !here.some((o) => o !== e && plain(o.label).includes(plain(e.label)))),
    );
  }
  return found.slice(0, most);
}
