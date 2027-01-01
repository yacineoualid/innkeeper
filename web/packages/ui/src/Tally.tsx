// SPDX-License-Identifier: Apache-2.0

import { cx } from "./cx.ts";

/** How many of something are at one place of their way. */
export interface Tallied {
  id: string;
  /** Where that is, such as "Live here". */
  name: string;
  n: number;
  tone: "success" | "primary" | "danger" | "neutral";
}

const colours = {
  success: "bg-success-fg",
  primary: "bg-primary",
  danger: "bg-danger",
  neutral: "bg-line-strong",
} as const;

/**
 * Where all of something are on their way, in numbers, and how much of the whole that is, in one bar. Nothing is said
 * by the bar alone.
 */
export function Tally({ label, all }: { label: string; all: readonly Tallied[] }) {
  const some = all.filter((t) => t.n > 0);
  return (
    <section
      aria-label={label}
      className="flex flex-col gap-3.5 rounded-xl border border-line bg-surface px-5 py-4"
    >
      <dl className="flex flex-wrap gap-x-9 gap-y-2.5">
        {all.map((t) => (
          <div key={t.id} className="flex flex-col">
            <dt className="flex items-center gap-2 text-sm text-fg-muted">
              <span aria-hidden className={cx("size-2.5 rounded-full", colours[t.tone])} />
              {t.name}
            </dt>
            <dd className="text-2xl font-semibold tabular-nums">{t.n.toLocaleString("en")}</dd>
          </div>
        ))}
      </dl>
      <div
        aria-hidden
        className="flex h-2.5 gap-0.5 overflow-hidden rounded-full bg-track forced-colors:border"
      >
        {some.map((t) => (
          <span
            key={t.id}
            className={cx("min-w-1.5 forced-colors:bg-[CanvasText]", colours[t.tone])}
            style={{ flexGrow: t.n, flexBasis: 0 }}
          />
        ))}
      </div>
    </section>
  );
}
