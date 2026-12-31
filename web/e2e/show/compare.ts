// SPDX-License-Identifier: AGPL-3.0-only

import {
  appendFileSync,
  copyFileSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  writeFileSync,
} from "node:fs";

/**
 * node compare.ts BEFORE AFTER OUT: puts the pictures of two folders beside each other on a page,
 * OUT/index.html, but only those that differ. Both were taken by the same browser on the same
 * machine, so what looks the same is the same file. It says which ones changed, also in the summary
 * of a run on GitHub, and is content with any answer.
 */
const [before, after, out] = process.argv.slice(2);
if (!before || !after || !out) throw new Error("usage: node compare.ts BEFORE AFTER OUT");

const pictures = (folder: string) => readdirSync(folder).filter((f) => f.endsWith(".png"));
const [was, is] = [new Set(pictures(before)), new Set(pictures(after))];
const all = [...new Set([...was, ...is])].sort();
const changed = all.filter(
  (f) =>
    !was.has(f) ||
    !is.has(f) ||
    !readFileSync(`${before}/${f}`).equals(readFileSync(`${after}/${f}`)),
);

for (const [side, from, has] of [
  ["before", before, was],
  ["after", after, is],
] as const) {
  mkdirSync(`${out}/${side}`, { recursive: true });
  for (const f of changed) if (has.has(f)) copyFileSync(`${from}/${f}`, `${out}/${side}/${f}`);
}

const side = (name: string, f: string, has: Set<string>) =>
  has.has(f)
    ? `<a href="${name}/${f}"><img src="${name}/${f}" alt="${f}, ${name}" loading="lazy"></a>`
    : "<p>There was none.</p>";
const rows = changed.map((f) => {
  const [page, kind] = f.replace(/\.png$/, "").split(".");
  return `<section class="${kind}"><h2>${page} <small>${kind}</small></h2><div>${side("before", f, was)}${side("after", f, is)}</div></section>`;
});
writeFileSync(
  `${out}/index.html`,
  `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<title>Pictures, before and after</title>
<style>
body { font: 15px/1.45 system-ui, sans-serif; margin: 24px; background: #888; color: #fff }
small { font-weight: 400 }
section > div { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; align-items: start }
section.phone > div, section.phone-dark > div { grid-template-columns: repeat(2, minmax(0, 390px)) }
img { width: 100%; display: block; border-radius: 6px }
</style>
<h1>Before and after: ${changed.length} of ${all.length} pictures differ</h1>
${rows.join("\n")}
</html>
`,
);

const pages = new Map<string, string[]>();
for (const f of changed) {
  const [page = "", kind = ""] = f.replace(/\.png$/, "").split(".");
  pages.set(page, [...(pages.get(page) ?? []), kind]);
}
const summary = [
  `### Pictures: ${changed.length} of ${all.length} differ`,
  "",
  changed.length > 0
    ? "Download **pictures** below, and open `index.html` in it: before and after, side by side."
    : "Every page looks as it did.",
  "",
  ...[...pages].map(([page, k]) => `- ${page}: ${k.join(", ")}`),
  "",
].join("\n");
console.log(summary);
if (process.env.GITHUB_STEP_SUMMARY) appendFileSync(process.env.GITHUB_STEP_SUMMARY, summary);
