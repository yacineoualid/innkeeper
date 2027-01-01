// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { cx } from "./cx.ts";

export interface Share {
  id: string;
  /** What it is. It can be a link. */
  name: ReactNode;
  /** A word more about it, such as how many have it. */
  note?: ReactNode;
  /** How much it is, in words. */
  value: ReactNode;
  /** The same as a number, for the bar. */
  size: number;
}

/**
 * Parts of something with their sizes, the most first: a bar for each, so that one sees at once what is large. The
 * largest is as long as the card, and nothing is said by the bar alone.
 */
export function Shares({
  label,
  shares,
  tone = "primary",
}: {
  label: string;
  shares: readonly Share[];
  /** "danger" is for what should be nothing, such as money that is late. */
  tone?: "primary" | "danger";
}) {
  const most = Math.max(0, ...shares.map((s) => s.size));
  return (
    <ul aria-label={label} className="divide-y divide-line text-sm">
      {shares.map((s) => (
        <li key={s.id} className="flex flex-col gap-2 py-3 first:pt-0 last:pb-0">
          <div className="flex flex-wrap items-baseline justify-between gap-x-4">
            <span className="min-w-0 [overflow-wrap:anywhere]">
              {s.name}
              {s.note && <span className="text-fg-muted"> {s.note}</span>}
            </span>{" "}
            <span className="ms-auto font-semibold whitespace-nowrap tabular-nums">{s.value}</span>
          </div>
          <div
            aria-hidden
            className="h-2 overflow-hidden rounded-full bg-track forced-colors:border"
          >
            {s.size > 0 && most > 0 && (
              <div
                className={cx(
                  "h-full rounded-full forced-colors:bg-[CanvasText]",
                  tone === "danger" ? "bg-danger" : "bg-primary",
                )}
                style={{ width: `${Math.max((s.size / most) * 100, 2)}%` }}
              />
            )}
          </div>
        </li>
      ))}
    </ul>
  );
}
