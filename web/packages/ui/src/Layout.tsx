// SPDX-License-Identifier: Apache-2.0

import { type ReactNode, useId } from "react";
import { cx } from "./cx.ts";
import { Heading, Under } from "./Heading.tsx";
import type { Tone } from "./tone.ts";

/** Card with a title, used for page sections. */
export function Card({
  title,
  description,
  actions,
  className,
  children,
}: {
  title: string;
  description?: ReactNode;
  /** Buttons or links at the top right. */
  actions?: ReactNode;
  className?: string;
  children: ReactNode;
}) {
  return (
    <section className={cx("rounded-xl border border-line bg-surface p-5 sm:p-6", className)}>
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
        <div className="min-w-0">
          <Heading className="text-lg font-semibold">{title}</Heading>
          {description && <div className="mt-0.5 text-sm text-fg-muted">{description}</div>}
        </div>
        {actions && <div className="flex max-w-full items-center gap-2">{actions}</div>}
      </div>
      <div className="mt-4 text-sm">
        <Under>{children}</Under>
      </div>
    </section>
  );
}

type Level = "normal" | Extract<Tone, "warning" | "danger">;

const meterFills: Record<Level, string> = {
  normal: "bg-fg",
  warning: "bg-lamp",
  danger: "bg-danger-fg",
};

const meterText: Record<Level, string> = {
  normal: "text-fg-muted",
  warning: "font-medium text-fg",
  danger: "font-medium text-danger-fg",
};

/**
 * How much of an allowance is used, such as disk space. The bar turns yellow
 * from warnAt and red from dangerAt (fractions of max), and the numbers are
 * always written out, so colour is never the only signal. Without max, the
 * allowance is unlimited and only the value is shown.
 */
export function Meter({
  label,
  value,
  max,
  format = String,
  warnAt = 0.8,
  dangerAt = 0.95,
}: {
  label: string;
  value: number;
  max?: number;
  /** Writes a value with its unit, such as "4.2 GB". */
  format?: (value: number) => string;
  warnAt?: number;
  dangerAt?: number;
}) {
  const id = useId();
  const ratio = max ? Math.min(value / max, 1) : 0;
  const level: Level = !max
    ? "normal"
    : ratio >= dangerAt
      ? "danger"
      : ratio >= warnAt
        ? "warning"
        : "normal";
  const text = max ? `${format(value)} of ${format(max)}` : `${format(value)}, unlimited`;
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-baseline justify-between gap-3 text-sm">
        <span id={`${id}-label`} className="font-medium">
          {label}
        </span>{" "}
        <span className={cx("tabular-nums", meterText[level])}>{text}</span>
      </div>
      {max !== undefined && (
        // biome-ignore lint/a11y/useSemanticElements: a native <meter> cannot be styled alike in every browser
        <div
          role="meter"
          aria-labelledby={`${id}-label`}
          aria-valuemin={0}
          aria-valuemax={max}
          aria-valuenow={Math.min(value, max)}
          aria-valuetext={text}
          className="h-2 overflow-hidden rounded-full bg-track forced-colors:border"
        >
          <div
            className={cx("h-full rounded-full forced-colors:bg-[CanvasText]", meterFills[level])}
            style={{ width: `${Math.max(ratio * 100, value > 0 ? 2 : 0)}%` }}
          />
        </div>
      )}
    </div>
  );
}
