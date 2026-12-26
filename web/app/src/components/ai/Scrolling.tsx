// SPDX-License-Identifier: AGPL-3.0-only

import type { ReactNode } from "react";

/** A longer text in a small place, such as a log that a model read. */
export function Scrolling({
  label,
  className,
  children,
}: {
  label: string;
  className: string;
  children: ReactNode;
}) {
  return (
    <section
      aria-label={label}
      // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrolling region must take the focus
      tabIndex={0}
      className={`overflow-auto rounded-lg border border-line bg-canvas p-3 font-mono text-xs break-words whitespace-pre-wrap focus-visible:outline-2 focus-visible:outline-focus ${className}`}
    >
      {children}
    </section>
  );
}
