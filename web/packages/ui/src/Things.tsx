// SPDX-License-Identifier: Apache-2.0

import { type ReactNode, useId } from "react";
import { cx } from "./cx.ts";

/** What a page is about, and beside it what one may also want to know. On a phone, one is below the other. */
export function Columns({ children, beside }: { children: ReactNode; beside: ReactNode }) {
  return (
    <div className="flex flex-wrap items-start gap-4.5">
      <div className="flex min-w-0 flex-[2_1_30rem] flex-col gap-4.5">{children}</div>
      <div className="flex min-w-0 flex-[1_1_18rem] flex-col gap-4.5">{beside}</div>
    </div>
  );
}

/** A list of what one has, such as mailboxes: a Thing for each. */
export function Things({ label, children }: { label: string; children: ReactNode }) {
  return (
    <ul
      aria-label={label}
      className="@container divide-y divide-line rounded-xl border border-line bg-surface px-4 text-sm sm:px-5"
    >
      {children}
    </ul>
  );
}

/** The class of the link or the button that opens a Thing: all of its line is that, but for what else can be pressed. */
export const thingLink =
  "text-start font-semibold [overflow-wrap:anywhere] after:absolute after:inset-0 after:-mx-2 after:rounded-lg focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-focus";

/** The class of a link, or of a button that looks like one, for something small beside what it is about. */
export const textLink =
  "rounded-sm font-medium text-primary-fg underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus";

/** One of them: what it is, how it is, and what one does with it most. */
export function Thing({
  icon,
  quiet = false,
  title,
  status,
  children,
  aside,
  words = false,
  actions,
  opens = false,
}: {
  icon?: ReactNode;
  /** It is there for others, such as an address that leads to a mailbox. */
  quiet?: boolean;
  /** Its name. If it opens, a link or a button with the class of thingLink. */
  title: ReactNode;
  /** A Badge beside the name. */
  status?: ReactNode;
  /** What is to say of it, in a line. */
  children?: ReactNode;
  /** A small picture of it, such as how full it is. On a phone it is below. */
  aside?: ReactNode;
  /** What is beside it is in words, such as what somebody may do: it gets more room, in lines. */
  words?: boolean;
  /** The one button for what people do with it most. */
  actions?: ReactNode;
  /** The name leads to a page, or opens it at the side. */
  opens?: boolean;
}) {
  return (
    <li className="relative flex flex-wrap items-center gap-x-4 gap-y-2.5 py-3">
      {icon && (
        <span
          aria-hidden
          className={cx(
            "grid size-10 shrink-0 place-items-center rounded-full",
            quiet ? "bg-track text-fg" : "bg-primary-soft text-primary-fg",
          )}
        >
          {icon}
        </span>
      )}
      <div
        className={cx(
          "flex min-w-0 flex-col",
          words ? "flex-[3_1_9rem]" : "flex-[1_1_8rem] sm:flex-[1_1_12rem]",
        )}
      >
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          {title}
          {status}
        </div>
        {children && <div className="text-fg-muted [overflow-wrap:anywhere]">{children}</div>}
      </div>
      {aside && (
        <div
          className={
            words
              ? // Beside the name if there is room for both, and else below it.
                "order-1 flex min-w-0 basis-full flex-col ps-14 @min-[38.5rem]:order-none @min-[38.5rem]:flex-[2_1_9rem] @min-[38.5rem]:ps-0"
              : "w-40 shrink-0 max-sm:order-last max-sm:w-full max-sm:ps-14"
          }
        >
          {aside}
        </div>
      )}
      {actions && (
        <div
          className={cx(
            "relative z-10 flex shrink-0 flex-wrap gap-2",
            words && "order-2 ps-14 @md:order-none @md:ps-0",
          )}
        >
          {actions}
        </div>
      )}
      {opens && (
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
          // A phone has no room for both, and the name says that it opens.
          className={cx("shrink-0 text-fg-muted rtl:rotate-180", !!actions && "max-sm:hidden")}
        >
          <path d="M9 5l7 7-7 7" />
        </svg>
      )}
    </li>
  );
}

/** How much of its room something takes, for the line of a Thing: the numbers, and a thin bar below them. */
export function Used({
  label,
  value,
  max,
  format = String,
  words,
  shows = false,
  nearly = 0.95,
}: {
  /** What it is of, such as "Room in hello@example.com". It is read out only. */
  label: string;
  value: number;
  max: number;
  format?: (value: number) => string;
  /** What stands there instead of both numbers, such as "31%". */
  words?: string;
  /** The label is seen, too. */
  shows?: boolean;
  /** From which share on it is red. */
  nearly?: number;
}) {
  const id = useId();
  const part = max > 0 ? Math.min(value / max, 1) : 0;
  const text = words ?? `${format(value)} of ${format(max)}`;
  return (
    <div className="flex flex-col gap-1.5">
      <span className="text-sm">
        <span id={id} className={shows ? "text-fg-muted" : "sr-only"}>
          {label}
          {!shows && ":"}{" "}
        </span>
        {words ? (
          <span className="font-medium tabular-nums">{words}</span>
        ) : (
          <>
            <span className="font-medium tabular-nums">{format(value)}</span>{" "}
            <span className="text-fg-muted">of {format(max)}</span>
          </>
        )}
      </span>
      {/* biome-ignore lint/a11y/useSemanticElements: a native <meter> cannot be styled alike in every browser */}
      <div
        role="meter"
        aria-labelledby={id}
        aria-valuemin={0}
        aria-valuemax={max}
        aria-valuenow={Math.min(value, max)}
        aria-valuetext={text}
        className="h-1.5 overflow-hidden rounded-full bg-track forced-colors:border"
      >
        <div
          className={cx(
            "h-full rounded-full forced-colors:bg-[CanvasText]",
            part >= nearly ? "bg-danger-fg" : "bg-primary",
          )}
          style={{ width: `${Math.max(part * 100, value > 0 ? 2 : 0)}%` }}
        />
      </div>
    </div>
  );
}

/** How something is that was looked at. */
export type CheckState = "good" | "better" | "bad" | "unknown";

export interface Check {
  id: string;
  state: CheckState;
  /** Such as "What you send is signed". */
  title: ReactNode;
  /** What that means, or what is not as it should be. */
  children?: ReactNode;
  /** What mends it. */
  action?: ReactNode;
}

const checkLooks: Record<CheckState, { says: string; color: string; path: string }> = {
  good: { says: "Good", color: "text-success-fg", path: "M5 12.5l4.5 4.5L19 7.5" },
  better: { says: "Could be better", color: "text-primary-fg", path: "M12 6v7M12 17.5h.01" },
  bad: { says: "Not good", color: "text-danger-fg", path: "M6 6l12 12M18 6L6 18" },
  unknown: { says: "Not known", color: "text-fg-muted", path: "M6 12h12" },
};

/** What was looked at, and how each of it is: said by its sign, and in words for whoever does not see that. */
export function Checks({ label, checks }: { label: string; checks: Check[] }) {
  return (
    <ul aria-label={label} className="divide-y divide-line text-sm">
      {checks.map((c) => {
        const look = checkLooks[c.state];
        return (
          <li
            key={c.id}
            className="flex flex-wrap items-center gap-x-3 gap-y-2 py-3 first:pt-0 last:pb-0"
          >
            <svg
              aria-hidden
              width="20"
              height="20"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth={2.4}
              strokeLinecap="round"
              strokeLinejoin="round"
              className={cx("mt-0.5 shrink-0 self-start", look.color)}
            >
              <path d={look.path} />
            </svg>
            <div className="min-w-0 flex-[1_1_12rem]">
              <p className="font-medium [overflow-wrap:anywhere]">
                <span className="sr-only">{look.says}: </span>
                {c.title}
              </p>
              {c.children && <div className="text-fg-muted">{c.children}</div>}
            </div>
            {c.action && <div className="max-sm:ps-8">{c.action}</div>}
          </li>
        );
      })}
    </ul>
  );
}

/** Things that hold, each with its name: what it is on the left, and what holds on the right. */
export function Facts({
  facts,
}: {
  facts: readonly (readonly [name: string, value: ReactNode])[];
}) {
  return (
    <dl className="flex flex-col gap-2 text-sm">
      {facts.map(([name, value]) => (
        <div key={name} className="flex flex-wrap items-baseline justify-between gap-x-4">
          <dt className="text-fg-muted">{name}</dt>
          <dd className="min-w-0 text-end [overflow-wrap:anywhere]">{value}</dd>
        </div>
      ))}
    </dl>
  );
}

/** Something more that one can do with what is open, with what holds now. The button or link around it has the class moreRow. */
export function More({
  icon,
  title,
  children,
}: {
  icon?: ReactNode;
  title: string;
  children?: ReactNode;
}) {
  return (
    <>
      {icon && (
        <span aria-hidden className="shrink-0 text-fg-muted">
          {icon}
        </span>
      )}
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="font-medium">{title}</span>{" "}
        {children && <span className="text-fg-muted">{children}</span>}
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
        className="shrink-0 text-fg-muted transition-transform motion-reduce:transition-none group-aria-expanded:rotate-90 rtl:rotate-180"
      >
        <path d="M9 5l7 7-7 7" />
      </svg>
    </>
  );
}

export const moreRow =
  "group flex w-full items-center gap-3 rounded-md py-3 text-start text-sm hover:text-primary-fg focus-visible:outline-2 focus-visible:outline-focus";
