// SPDX-License-Identifier: AGPL-3.0-only

import { Button } from "@innkeeper/ui";
import { useState } from "react";
import { type Block, blocks, type Inline } from "../../lib/markdown.ts";

/**
 * A model's answer: text, lists and commands, and nothing that leads anywhere. What the staff write
 * is rich: it has headings, links and pictures, too.
 */
export function Answer({
  text,
  rich,
}: {
  text: string;
  /** What pages of ours get behind their address, such as the language. */
  rich?: { query: string };
}) {
  return (
    <div className="flex min-w-0 flex-col gap-3 break-words">
      {blocks(text, rich !== undefined).map((b, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: an answer only grows at its end
        <Part key={i} block={b} query={rich?.query} />
      ))}
    </div>
  );
}

function Part({ block, query }: { block: Block; query: string | undefined }) {
  switch (block.kind) {
    case "code":
      if (query !== undefined) return <Shown text={block.text} />;
      return <Command text={block.text} />;
    case "picture":
      return (
        <img
          src={`/store/help-pictures/${block.id}`}
          alt={block.text}
          loading="lazy"
          className="max-w-full self-start rounded-lg border border-line"
        />
      );
    case "heading": {
      if (query !== undefined) {
        const Heading = block.level > 2 ? "h3" : "h2";
        return (
          <Heading className={`mt-3 font-semibold ${block.level > 2 ? "" : "text-lg"}`}>
            <Words text={block.text} query={query} />
          </Heading>
        );
      }
      return (
        <p className="font-semibold">
          <Words text={block.text} />
        </p>
      );
    }
    case "paragraph":
      return (
        <p>
          <Words text={block.text} query={query} />
        </p>
      );
    case "list": {
      const items = block.items.map((item, i) => (
        <li
          // biome-ignore lint/suspicious/noArrayIndexKey: as above
          key={i}
          className={["", "ms-5", "ms-10", "ms-14"][item.depth]}
        >
          <Words text={item.text} query={query} />
        </li>
      ));
      return block.ordered ? (
        <ol start={block.start} className="flex list-decimal flex-col gap-1 ps-6">
          {items}
        </ol>
      ) : (
        <ul className="flex list-disc flex-col gap-1 ps-6">{items}</ul>
      );
    }
  }
}

function Words({ text, query = "" }: { text: Inline[]; query?: string }) {
  return text.map((t, i) => {
    const key = `${i}`;
    switch (t.kind) {
      case "code":
        return (
          <code key={key} className="rounded bg-canvas px-1 py-0.5 font-mono text-[0.9em]">
            {t.text}
          </code>
        );
      case "strong":
        return <strong key={key}>{t.text}</strong>;
      case "emphasis":
        return <em key={key}>{t.text}</em>;
      case "link":
        return (
          <a
            key={key}
            href={t.to.startsWith("/store/") ? `${t.to}${query}` : t.to}
            rel="noopener noreferrer"
            className="underline underline-offset-4"
          >
            {t.text}
          </a>
        );
      default:
        return t.text;
    }
  });
}

/** Text as it is to be entered. */
function Shown({ text }: { text: string }) {
  return (
    <pre className="overflow-x-auto rounded-lg border border-line bg-canvas p-3 font-mono text-sm">
      {text}
    </pre>
  );
}

/** Something to run, with the word to read it first. */
function Command({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <figure className="flex flex-col gap-1">
      <Shown text={text} />
      <figcaption className="flex items-center justify-between gap-3 text-xs text-fg-muted">
        Read it before you run it.
        <Button
          size="sm"
          onClick={() => {
            void navigator.clipboard?.writeText(text).then(() => setCopied(true));
          }}
        >
          {copied ? "Copied" : "Copy"}
        </Button>
      </figcaption>
    </figure>
  );
}
