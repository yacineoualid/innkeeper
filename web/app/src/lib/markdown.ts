// SPDX-License-Identifier: AGPL-3.0-only

/**
 * The little Markdown that a model's answer may have (ADR-0042, decision 13). A link becomes
 * its text and its address, and a picture its text: nothing in an answer leads anywhere, or
 * is fetched from anywhere.
 */

export type Inline = { kind: "text" | "code" | "strong" | "emphasis"; text: string };

export type Block =
  | { kind: "paragraph" | "heading"; text: Inline[] }
  | { kind: "code"; text: string }
  | { kind: "list"; ordered: boolean; start: number; items: { text: Inline[]; depth: number }[] };

const inlinePattern =
  /`([^`\n]+)`|\*\*([^*\n]+)\*\*|(?<![\w*])\*([^*\s][^*\n]*)\*(?![\w*])|(?<!\w)_([^_\s][^_\n]*)_(?!\w)/g;

function plain(text: string): string {
  return text
    .replace(/!\[([^\]\n]*)\]\([^)\s]*(?:\s+"[^"\n]*")?\)/g, "$1")
    .replace(/\[([^\]\n]+)\]\(([^)\s]*)(?:\s+"[^"\n]*")?\)/g, (_, label: string, to: string) =>
      to && to !== label ? `${label} (${to})` : label,
    );
}

/** Splits a line of text into what is code, strong, emphasised and neither. */
export function inline(text: string): Inline[] {
  const out: Inline[] = [];
  let at = 0;
  for (const m of text.matchAll(inlinePattern)) {
    if (m.index > at) out.push({ kind: "text", text: plain(text.slice(at, m.index)) });
    if (m[1] !== undefined) out.push({ kind: "code", text: m[1] });
    else if (m[2] !== undefined) out.push({ kind: "strong", text: plain(m[2]) });
    else out.push({ kind: "emphasis", text: plain(m[3] ?? m[4] ?? "") });
    at = m.index + m[0].length;
  }
  if (at < text.length) out.push({ kind: "text", text: plain(text.slice(at)) });
  return out;
}

const item = /^(\s*)(?:([-*+])|(\d{1,4})[.)])\s+(.*)$/;

/** Splits an answer into its blocks. It may still be growing. */
export function blocks(markdown: string): Block[] {
  const out: Block[] = [];
  const lines = markdown.replace(/\r\n?/g, "\n").split("\n");
  let words: string[] = [];
  const flush = () => {
    if (words.length > 0) out.push({ kind: "paragraph", text: inline(words.join(" ")) });
    words = [];
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i] ?? "";
    const fence = /^\s*(```+|~~~+)/.exec(line)?.[1];
    if (fence) {
      flush();
      const code: string[] = [];
      for (i++; i < lines.length && !(lines[i] ?? "").trim().startsWith(fence); i++) {
        code.push(lines[i] ?? "");
      }
      out.push({ kind: "code", text: code.join("\n") });
      continue;
    }
    const heading = /^\s{0,3}#{1,6}\s+(.*?)\s*#*$/.exec(line)?.[1];
    if (heading !== undefined) {
      flush();
      out.push({ kind: "heading", text: inline(heading) });
      continue;
    }
    const m = item.exec(line);
    if (m) {
      flush();
      const ordered = m[3] !== undefined;
      const depth = Math.min(Math.floor((m[1] ?? "").length / 2), 3);
      const one = { text: inline(m[4] ?? ""), depth };
      const last = out.at(-1);
      if (last?.kind === "list" && (last.ordered === ordered || depth > 0)) last.items.push(one);
      else out.push({ kind: "list", ordered, start: Number(m[3] ?? 1), items: [one] });
      continue;
    }
    if (line.trim() === "" || /^\s*([-*_])(\s*\1){2,}\s*$/.test(line)) {
      flush();
      continue;
    }
    const last = out.at(-1);
    // A line that goes on with an item is set in, as below "- ".
    if (words.length === 0 && last?.kind === "list" && /^\s{2,}\S/.test(line)) {
      last.items.at(-1)?.text.push({ kind: "text", text: " " }, ...inline(line.trim()));
      continue;
    }
    words.push(line.trim().replace(/^>\s?/, ""));
  }
  flush();
  return out;
}
