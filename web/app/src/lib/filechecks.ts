// SPDX-License-Identifier: AGPL-3.0-only

import { type FoundFile, FoundFileKind, FoundFileSign } from "@innkeeper/api";

const signs: Record<FoundFileSign, string> = {
  [FoundFileSign.UNSPECIFIED]: "it looks harmful",
  [FoundFileSign.RUNS_REQUEST]: "it runs whatever a visitor sends",
  [FoundFileSign.RUNS_HIDDEN]: "it runs code that is hidden in it",
  [FoundFileSign.HIDES_NAMES]: "it hides which functions it calls",
  [FoundFileSign.KNOWN_SHELL]: "it has the name of a well-known back door in it",
  [FoundFileSign.CODE_IN_PICTURE]: "it calls itself a picture, and has a program in it",
  [FoundFileSign.FALSE_PAGE]:
    "it asks for a password or a card under the name of a bank or a well-known firm",
  [FoundFileSign.RUNS_PICTURES]: "it has the web server run pictures or other files as programs",
};

/** Whether nothing explains a file but that somebody broke in. */
export function looksHarmful(f: FoundFile): boolean {
  return f.signs.length > 0 || f.virus !== "" || f.kind === FoundFileKind.OUT_OF_PLACE;
}

/** Why a file is on the list, in a sentence or two. */
export function describeFound(f: FoundFile): string {
  const out: string[] = [];
  switch (f.kind) {
    case FoundFileKind.CHANGED:
      out.push(`It is not as the makers of ${f.of} published it`);
      break;
    case FoundFileKind.ADDED:
      out.push(`It is a program among the files of ${f.of}, whose makers did not put it there`);
      break;
    case FoundFileKind.OUT_OF_PLACE:
      out.push("It is a program among the uploads, where only pictures and documents belong");
      break;
    case FoundFileKind.VIRUS:
      out.push(`ClamAV knows it as ${f.virus}`);
      break;
  }
  const why = f.signs.map((s) => signs[s] ?? signs[FoundFileSign.UNSPECIFIED]);
  if (why.length > 0) {
    const last = why.pop();
    out.push(why.length > 0 ? `${why.join(", ")} and ${last}` : `${last}`);
  }
  return `${out.map((s) => s.charAt(0).toUpperCase() + s.slice(1)).join(". ")}.`;
}
