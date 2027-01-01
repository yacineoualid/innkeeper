// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { cx } from "./cx.ts";

/**
 * How a number went, as a line without axes: for a card, beside the number itself. What it shows is said in the
 * label, as nobody can read a value from it.
 */
export function Trend({
  values,
  label,
  className,
}: {
  values: readonly number[];
  /** Such as "Page views of the last 14 days, from 96 to 182". */
  label: string;
  className?: string;
}) {
  const [width, height, edge] = [220, 56, 4];
  const top = Math.max(1, ...values);
  const step = (width - 2 * edge) / Math.max(values.length - 1, 1);
  const points = values.map(
    (v, i) =>
      [edge + i * step, height - edge - (Math.max(v, 0) / top) * (height - 2 * edge)] as const,
  );
  const last = points.at(-1);
  return (
    <svg
      role="img"
      aria-label={label}
      viewBox={`0 0 ${width} ${height}`}
      className={cx("h-auto text-primary-fg", className)}
    >
      <polyline
        points={points.map((p) => p.map((n) => n.toFixed(1)).join(",")).join(" ")}
        fill="none"
        stroke="currentColor"
        strokeWidth={2.5}
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      {last && <circle cx={last[0]} cy={last[1]} r={3} fill="currentColor" />}
    </svg>
  );
}

/** A column of a small chart. */
export interface Bar {
  /** What it stands for, such as "18 December". */
  name: string;
  value: number;
}

/**
 * A number by the day, the week or the month, where the last one is not over yet. Only the first, the largest and
 * the last have their number on them, and a table for whoever does not see it has them all.
 */
export function Bars({
  bars,
  label,
  head,
  format = (n) => n.toLocaleString(),
}: {
  bars: readonly Bar[];
  label: string;
  /** What a column stands for, and what is counted, such as ["Day", "Page views"]. */
  head: readonly [string, string];
  format?: (value: number) => string;
}) {
  const top = Math.max(1, ...bars.map((b) => b.value));
  const largest = bars.findIndex((b) => b.value === top);
  const last = bars.length - 1;
  return (
    <figure>
      <div
        aria-hidden
        className="flex h-44 items-end gap-1 border-b border-line sm:gap-1.5"
        data-testid="bars"
      >
        {bars.map((b, i) => (
          <div
            key={b.name}
            title={`${b.name}: ${format(b.value)}`}
            className="flex h-full min-w-0 flex-1 flex-col items-center justify-end gap-1"
          >
            <span className="h-5 text-xs font-semibold whitespace-nowrap tabular-nums">
              {(i === 0 || i === largest || i === last) && format(b.value)}
            </span>
            <span
              className={cx(
                "w-full max-w-9 rounded-t-sm",
                i === last ? "bg-primary" : "bg-chart-quiet",
              )}
              style={{ height: b.value > 0 ? `max(2px, ${(b.value / top) * 78}%)` : 0 }}
            />
          </div>
        ))}
      </div>
      <div aria-hidden className="mt-1.5 flex justify-between gap-4 text-xs text-fg-muted">
        <span>{bars[0]?.name}</span>
        <span>{bars[last]?.name}, so far</span>
      </div>
      {/* A table is as wide as what is in it, whatever its class says. */}
      <div className="sr-only">
        <table>
          <caption>{label}</caption>
          <thead>
            <tr>
              <th scope="col">{head[0]}</th>
              <th scope="col">{head[1]}</th>
            </tr>
          </thead>
          <tbody>
            {bars.map((b) => (
              <tr key={b.name}>
                <th scope="row">{b.name}</th>
                <td>{format(b.value)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </figure>
  );
}

/** One of the last times that something ran. */
export interface Ran {
  /** Which one, such as a time. */
  name: string;
  /** How long it took, or how much it was. */
  value: number;
  failed?: boolean;
}

/** The last times that something ran, the oldest first: how long each took, and in red those that went wrong. */
export function LastRuns({ runs, label }: { runs: readonly Ran[]; label: string }) {
  const top = Math.max(1, ...runs.map((r) => r.value));
  return (
    <div role="img" aria-label={label} className="flex h-14 items-end gap-1">
      {runs.map((r) => (
        <span
          key={r.name}
          title={r.name}
          className={cx(
            "max-w-6 min-w-0 flex-1 rounded-t-sm",
            r.failed ? "bg-danger" : "bg-chart-quiet",
          )}
          style={{ height: `${Math.max(12, (r.value / top) * 100)}%` }}
        />
      ))}
    </div>
  );
}

/** A night of the last ones, and whether something was kept in it. */
export interface Night {
  /** Such as "Wed". */
  day: string;
  kept: boolean;
}

/** The last nights, each as a small door: green if there is a copy from it. */
export function Nights({ nights }: { nights: readonly Night[] }) {
  return (
    <ul className="flex justify-between gap-1.5">
      {nights.map((n) => (
        <li key={n.day} className="flex flex-col items-center gap-1.5 text-xs text-fg-muted">
          <span
            aria-hidden
            className={cx(
              "grid h-9 w-7 place-items-center rounded-t-full rounded-b-sm border-2",
              n.kept ? "border-transparent bg-success-soft text-success-fg" : "border-line",
            )}
          >
            {n.kept && (
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" aria-hidden>
                <path
                  d="M5 12.5l4.5 4.5L19 7.5"
                  stroke="currentColor"
                  strokeWidth={2.8}
                  strokeLinecap="round"
                  strokeLinejoin="round"
                />
              </svg>
            )}
          </span>
          {n.day}
          <span className="sr-only">{n.kept ? ": there is a copy" : ": no copy"}</span>
        </li>
      ))}
    </ul>
  );
}

/** A door without a light, for what nobody can get to now. It fills what it is in. */
export function DarkDoor({ label }: { label: string }) {
  return (
    <div
      role="img"
      aria-label={label}
      className="grid size-full place-items-center bg-track text-line-strong"
    >
      <svg viewBox="0 0 190 244" aria-hidden className="h-3/5" fill="none" stroke="currentColor">
        <path d="M8 240V95a87 87 0 0 1 174 0v145z" strokeWidth={7} />
        <path
          d="M95 62a28 28 0 0 1 15 51.5l7 54.5H73l7-54.5A28 28 0 0 1 95 62z"
          strokeWidth={7}
          strokeLinejoin="round"
        />
      </svg>
    </div>
  );
}

/** The look of a tile: a link to something that one can do, with a small picture before it. */
export const tileClasses =
  "flex min-h-14 items-center gap-3 rounded-lg border border-line bg-surface px-4 py-2 text-sm font-medium transition-colors hover:border-line-strong focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus [&_svg]:shrink-0 [&_svg]:text-primary-fg";

/** Settings, each with what holds now. The link around each is the caller's, with the class of settingClasses. */
export function Settings({ label, children }: { label: string; children: ReactNode }) {
  return (
    <ul
      aria-label={label}
      className="divide-y divide-line overflow-hidden rounded-xl border border-line bg-surface"
    >
      {children}
    </ul>
  );
}

export const settingClasses =
  "flex items-center gap-x-4 px-5 py-3 text-sm hover:bg-canvas focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus";

/** What stands in such a link: its name, and what holds now. */
export function Setting({ name, children }: { name: string; children: ReactNode }) {
  return (
    <>
      <span className="flex min-w-0 flex-1 flex-col gap-x-4 sm:flex-row">
        <span className="shrink-0 font-semibold sm:w-52">{name}</span>{" "}
        <span className="min-w-0 text-fg-muted [overflow-wrap:anywhere]">{children}</span>
      </span>
      <svg
        aria-hidden
        width="18"
        height="18"
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        strokeWidth={2}
        strokeLinecap="round"
        strokeLinejoin="round"
        className="shrink-0 text-fg-muted"
      >
        <path d="M9 5l7 7-7 7" />
      </svg>
    </>
  );
}
