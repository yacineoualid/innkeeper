// SPDX-License-Identifier: AGPL-3.0-only

import { Button } from "@innkeeper/ui";
import { Check, Copy } from "lucide-react";
import { useState } from "react";

/** A read-only value with a button that copies it. */
export function CopyField({
  label,
  value,
  caption,
}: {
  label: string;
  value: string;
  /** What is shown above it, where nothing else says what it is. */
  caption?: string;
}) {
  const [copied, setCopied] = useState(false);
  async function copy() {
    await navigator.clipboard.writeText(value);
    setCopied(true);
  }
  const field = (
    <div className="flex gap-2">
      <input
        readOnly
        aria-label={label}
        value={value}
        onFocus={(e) => e.target.select()}
        className="min-w-0 flex-1 rounded-md border border-line-strong bg-surface px-2 py-1 font-mono text-xs text-fg"
      />
      <Button aria-label={`Copy the ${label.toLowerCase()}`} onClick={() => void copy()}>
        {copied ? <Check aria-hidden size={14} /> : <Copy aria-hidden size={14} />}
        {copied ? "Copied" : "Copy"}
      </Button>
    </div>
  );
  if (!caption) return field;
  return (
    <div className="flex flex-col gap-1">
      <span aria-hidden className="text-xs text-fg-muted">
        {caption}
      </span>
      {field}
    </div>
  );
}
