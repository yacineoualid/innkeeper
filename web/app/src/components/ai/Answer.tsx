// SPDX-License-Identifier: AGPL-3.0-only

import { Button } from "@innkeeper/ui";
import { useState } from "react";
import { type Block, blocks, type Inline } from "../../lib/markdown.ts";

/** A model's answer: text, lists and commands, and nothing that leads anywhere. */
export function Answer({ text }: { text: string }) {
  return (
    <div className="flex min-w-0 flex-col gap-3 break-words">
      {blocks(text).map((b, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: an answer only grows at its end
        <Part key={i} block={b} />
      ))}
    </div>
  );
}

function Part({ block }: { block: Block }) {
  switch (block.kind) {
    case "code":
      return <Command text={block.text} />;
    case "heading":
      return (
        <p className="font-semibold">
          <Words text={block.text} />
        </p>
      );
    case "paragraph":
      return (
        <p>
          <Words text={block.text} />
        </p>
      );
    case "list": {
      const items = block.items.map((item, i) => (
        <li
          // biome-ignore lint/suspicious/noArrayIndexKey: as above
          key={i}
          className={["", "ms-5", "ms-10", "ms-14"][item.depth]}
        >
          <Words text={item.text} />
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

function Words({ text }: { text: Inline[] }) {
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
      default:
        return t.text;
    }
  });
}

/** Something to run, with the word to read it first. */
function Command({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <figure className="flex flex-col gap-1">
      <pre className="overflow-x-auto rounded-lg border border-line bg-canvas p-3 font-mono text-sm">
        {text}
      </pre>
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
