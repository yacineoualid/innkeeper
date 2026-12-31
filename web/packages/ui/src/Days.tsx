// SPDX-License-Identifier: Apache-2.0

import { useEffect, useId, useRef } from "react";
import { cx } from "./cx.ts";

/** A day that can be chosen, or one of several moments of it. */
export interface DayChoice {
  id: string;
  /** Above the number, such as "Yesterday" or "Mon". */
  top: string;
  /** Of the month. */
  day: number;
  /** Below the number, such as "Dec", or the time of one of several on a day. */
  bottom: string;
  /** All of it, for whoever hears it, such as "Tuesday, 29 December, 02:14". */
  label: string;
}

/** Days beside each other, one of which is chosen, such as those of which there are backups. On a phone the row scrolls. */
export function Days({
  legend,
  name,
  days,
  value,
  onChange,
}: {
  /** What is chosen by it. It is read out only. */
  legend: string;
  /** Tells the group from others on the page. */
  name: string;
  days: readonly DayChoice[];
  value: string;
  onChange: (id: string) => void;
}) {
  const id = useId();
  const row = useRef<HTMLDivElement>(null);
  // The chosen one is in sight, also after a day has come that is out of the row.
  // biome-ignore lint/correctness/useExhaustiveDependencies: again for each choice
  useEffect(() => {
    const at = row.current?.querySelector<HTMLElement>("input:checked")?.parentElement;
    const box = row.current;
    if (!at || !box) return;
    if (at.offsetLeft < box.scrollLeft) box.scrollLeft = at.offsetLeft - 8;
    const end = at.offsetLeft + at.offsetWidth;
    if (end > box.scrollLeft + box.clientWidth) box.scrollLeft = end - box.clientWidth + 8;
  }, [value]);
  return (
    <fieldset className="min-w-0">
      <legend className="sr-only">{legend}</legend>
      <div ref={row} className="relative -m-1 flex gap-2 overflow-x-auto p-1">
        {days.map((d) => {
          const on = d.id === value;
          return (
            <label
              key={d.id}
              className={cx(
                "relative flex min-h-20.5 max-w-28 min-w-19.5 flex-1 cursor-pointer flex-col items-center justify-center rounded-lg border-2 px-1 py-2 text-xs has-focus-visible:outline-2 has-focus-visible:outline-offset-1 has-focus-visible:outline-focus",
                on ? "border-primary-fg bg-primary-soft" : "border-line hover:border-line-strong",
              )}
            >
              <input
                type="radio"
                name={`${name}-${id}`}
                value={d.id}
                checked={on}
                aria-label={d.label}
                onChange={() => onChange(d.id)}
                className="absolute inset-0 cursor-pointer appearance-none rounded-lg focus-visible:outline-none"
              />
              <span aria-hidden className="text-fg-muted">
                {d.top}
              </span>
              <span aria-hidden className="text-xl leading-snug font-semibold tabular-nums">
                {d.day}
              </span>
              <span aria-hidden className="text-fg-muted">
                {d.bottom}
              </span>
            </label>
          );
        })}
      </div>
    </fieldset>
  );
}
