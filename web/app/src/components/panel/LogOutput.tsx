// SPDX-License-Identifier: AGPL-3.0-only

import type { ProcessLogLine } from "@innkeeper/api";
import { useEffect, useRef } from "react";
import { logTime } from "../../lib/processes.ts";

/**
 * Lines of a process's output with their times, in a region that scrolls.
 * With follow, it stays at the newest line as lines come, unless the reader
 * scrolled up.
 */
export function LogOutput({
  label,
  lines,
  follow = false,
}: {
  label: string;
  lines: ProcessLogLine[];
  follow?: boolean;
}) {
  const region = useRef<HTMLElement>(null);
  const atEnd = useRef(true);
  // biome-ignore lint/correctness/useExhaustiveDependencies: new lines move the end.
  useEffect(() => {
    const el = region.current;
    if (el && follow && atEnd.current) el.scrollTop = el.scrollHeight;
  }, [follow, lines]);
  return (
    <section
      ref={region}
      aria-label={label}
      onScroll={(e) => {
        const el = e.currentTarget;
        atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
      }}
      // The log scrolls, so it takes focus to scroll by keyboard.
      // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrolling region must be focusable.
      tabIndex={0}
      className="max-h-96 overflow-auto rounded-md bg-canvas p-3 focus-visible:outline-2 focus-visible:outline-focus"
    >
      <pre className="font-mono text-xs whitespace-pre-wrap break-all">
        {lines.map((l) => `${logTime(l.time)}  ${l.text}`).join("\n")}
      </pre>
    </section>
  );
}
