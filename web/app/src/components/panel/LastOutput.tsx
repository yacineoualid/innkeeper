// SPDX-License-Identifier: AGPL-3.0-only

import { useId } from "react";

/** The last lines that a program wrote before it stopped, from its server's status. */
export function LastOutput({
  lines,
  caption = "Its last output",
}: {
  lines: string[];
  caption?: string;
}) {
  const id = useId();
  if (lines.length === 0) return null;
  return (
    <figure className="flex flex-col gap-1" aria-labelledby={id}>
      <figcaption id={id} className="text-xs text-fg-muted">
        {caption}
      </figcaption>
      <pre className="max-h-48 overflow-auto rounded-md border border-line bg-canvas p-2 font-mono text-xs whitespace-pre-wrap break-all">
        {lines.join("\n")}
      </pre>
    </figure>
  );
}
