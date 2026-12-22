// SPDX-License-Identifier: AGPL-3.0-only

/** A line of a comparison: in both texts, only in the old, only in the new, or lines left out. */
export interface DiffLine {
  kind: "same" | "removed" | "added" | "gap";
  text: string;
}

/**
 * Compares two short texts line by line, and leaves out what is the same but
 * for a few lines around each change. It compares each line with each other
 * line, so it is for files of some hundred lines.
 */
export function diffLines(before: string, after: string, around = 2): DiffLine[] {
  const a = before.replace(/\n$/, "").split("\n");
  const b = after.replace(/\n$/, "").split("\n");
  // common[i][j] is how many lines a from i and b from j have in common.
  const common = Array.from({ length: a.length + 1 }, () =>
    new Array<number>(b.length + 1).fill(0),
  );
  const at = (i: number, j: number) => common[i]?.[j] ?? 0;
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      const row = common[i];
      if (row) row[j] = a[i] === b[j] ? at(i + 1, j + 1) + 1 : Math.max(at(i + 1, j), at(i, j + 1));
    }
  }
  const all: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      all.push({ kind: "same", text: a[i] ?? "" });
      i++;
      j++;
    } else if (j >= b.length || (i < a.length && at(i + 1, j) >= at(i, j + 1))) {
      all.push({ kind: "removed", text: a[i++] ?? "" });
    } else {
      all.push({ kind: "added", text: b[j++] ?? "" });
    }
  }
  const near = all.map((_, n) =>
    all.slice(Math.max(0, n - around), n + around + 1).some((l) => l.kind !== "same"),
  );
  const out: DiffLine[] = [];
  all.forEach((line, n) => {
    if (near[n]) out.push(line);
    else if (out.at(-1)?.kind !== "gap") out.push({ kind: "gap", text: "…" });
  });
  return out;
}
