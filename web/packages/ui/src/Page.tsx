// SPDX-License-Identifier: Apache-2.0

import { type ReactNode, useId } from "react";
import { cx } from "./cx.ts";
import { Heading } from "./Heading.tsx";

/**
 * The head of a page: where it belongs, what it is about, how that is, and the one or two things
 * that people come here to do.
 */
export function PageHead({
  title,
  back,
  status,
  actions,
  children,
}: {
  title: ReactNode;
  /** A link to the page above it. */
  back?: ReactNode;
  /** A Badge beside the title. */
  status?: ReactNode;
  /** The main button last. */
  actions?: ReactNode;
  /** One sentence, if the title does not say it all. */
  children?: ReactNode;
}) {
  return (
    <header className="flex flex-wrap items-end justify-between gap-x-6 gap-y-4">
      <div className="flex min-w-0 flex-col gap-1.5">
        {back && (
          <div className="text-sm font-medium text-primary-fg underline-offset-4 [&_a]:underline">
            {back}
          </div>
        )}
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
          <h1 className="text-3xl font-semibold [overflow-wrap:anywhere]">{title}</h1>
          {status}
        </div>
        {children && <div className="max-w-2xl text-base text-fg-muted">{children}</div>}
      </div>
      {actions && <div className="flex max-w-full flex-wrap items-center gap-2.5">{actions}</div>}
    </header>
  );
}

/** Something that waits for a person. */
export interface Need {
  id: string;
  /** What it is, such as "Your card runs out before the next bill". On a phone, it can be the link. */
  title: ReactNode;
  /** What it means, in one sentence. */
  children?: ReactNode;
  icon?: ReactNode;
  /** Since when, or by when, in a few words. */
  when?: ReactNode;
  /** A small picture of it, such as how a disk fills up. */
  picture?: ReactNode;
  /** The button that settles it. On the lamp, give it the class of needButton. */
  action?: ReactNode;
  /** Something less, such as "Remind me later". */
  aside?: ReactNode;
}

/** The look of the button in what needs somebody: dark on the lamp, in both themes. */
export const needButton =
  "inline-flex min-h-11 min-w-28 items-center justify-center rounded-md border border-transparent bg-on-lamp px-4 py-2 text-center text-sm font-semibold text-white transition-opacity hover:opacity-85 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-on-lamp disabled:opacity-60";

// On a computer, all of it stands in one line. On a phone, the clock is beside the words, and since when
// it is so and the button are below them.
const row =
  "grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-4 gap-y-2 sm:flex sm:flex-nowrap";
const what = "col-start-2 min-w-0 sm:flex-1";
const since = "col-start-2 sm:shrink-0";
const settles = "col-start-2 sm:shrink-0";
const less = "col-start-3 row-start-1 -me-2 self-start sm:me-0 sm:self-center";

/**
 * What needs somebody, each with what settles it. It is lit, and nothing else on a page is: with
 * nothing to do, there is no lamp, and this is nothing at all.
 */
export function NeedsYou({
  needs,
  label = "Needs you",
  more,
}: {
  needs: Need[];
  label?: string;
  /** Where the others are, if these are not all. */
  more?: ReactNode;
}) {
  if (needs.length === 0) return null;
  return (
    <section
      aria-label={label}
      className="rounded-xl border border-transparent bg-lamp px-5 text-on-lamp"
    >
      <ul className="divide-y divide-on-lamp/20">
        {needs.map((n) => (
          <li key={n.id} className={cx(row, "py-4")}>
            {n.icon && (
              <span aria-hidden className="shrink-0 self-start sm:self-center">
                {n.icon}
              </span>
            )}
            <div className={what}>
              <p className="font-semibold [overflow-wrap:anywhere] sm:text-lg">{n.title}</p>
              {n.children && <div className="text-sm">{n.children}</div>}
            </div>
            {n.when && <span className={cx(since, "text-sm")}>{n.when}</span>}
            {n.action && <div className={settles}>{n.action}</div>}
            {n.aside && <div className={less}>{n.aside}</div>}
          </li>
        ))}
      </ul>
      {more && (
        <div className="border-t border-on-lamp/20 py-3 text-sm font-semibold underline-offset-4 [&_a]:underline">
          {more}
        </div>
      )}
    </section>
  );
}

/**
 * What can wait until somebody has the time for it, each with a small lamp: a page that is yellow all
 * over says nothing any more.
 */
export function NeedsLater({ needs, label }: { needs: Need[]; label: string }) {
  if (needs.length === 0) return null;
  return (
    <ul
      aria-label={label}
      className="divide-y divide-line rounded-xl border border-line bg-surface px-5"
    >
      {needs.map((n) => (
        <li key={n.id} className={cx(row, "py-3.5")}>
          {n.icon && (
            <span
              aria-hidden
              className="relative grid size-10 shrink-0 place-items-center self-start rounded-lg bg-track sm:self-center"
            >
              {n.icon}
              <span className="absolute -top-0.5 -right-0.5 size-2.5 rounded-full bg-lamp ring-2 ring-surface" />
            </span>
          )}
          <div className={what}>
            <p className="font-semibold [overflow-wrap:anywhere]">{n.title}</p>
            {n.children && <div className="text-sm text-fg-muted">{n.children}</div>}
          </div>
          {n.picture}
          {n.when && <span className={cx(since, "text-sm text-fg-muted")}>{n.when}</span>}
          {n.action && <div className={settles}>{n.action}</div>}
          {n.aside && <div className={less}>{n.aside}</div>}
        </li>
      ))}
    </ul>
  );
}

/** Nothing waits for them: a door without a light, and what they may like to know. */
export function NothingNeeded({
  title = "Nothing needs you",
  children,
  action,
}: {
  title?: string;
  children?: ReactNode;
  action?: ReactNode;
}) {
  return (
    <section
      aria-label="Needs you"
      className="flex flex-wrap items-center gap-x-4 gap-y-3 rounded-xl border border-line bg-surface px-5 py-4"
    >
      <span
        aria-hidden
        className="h-10 w-8.5 shrink-0 rounded-t-full rounded-b-sm border-2 border-line-strong"
      />
      <div className="min-w-0 flex-[1_1_16rem]">
        <p className="text-lg font-semibold">{title}</p>
        {children && <div className="text-sm text-fg-muted">{children}</div>}
      </div>
      {action}
    </section>
  );
}

/** One number that says much, with what one has to know to read it. */
export function BigNumber({
  label,
  value,
  share,
  nearly = 0.9,
  children,
}: {
  /** What it counts. It can be a link that covers all of the box. */
  label: ReactNode;
  value: ReactNode;
  /** How much of all there is that is, from 0 to 1, as a bar. The value has to say it, too. */
  share?: number;
  /** From which share on the bar is red. */
  nearly?: number;
  /** Such as "210 € more than in November". */
  children?: ReactNode;
}) {
  const id = useId();
  return (
    <section
      aria-labelledby={id}
      className="relative flex flex-col gap-1 rounded-xl border border-line bg-surface p-5"
    >
      <Heading id={id} className="text-sm font-medium text-fg-muted">
        {label}
      </Heading>
      <p className="text-2xl font-semibold tabular-nums">{value}</p>
      {share !== undefined && (
        <span
          aria-hidden
          className="my-1 block h-1.5 overflow-hidden rounded-full bg-track forced-colors:border"
        >
          <span
            className={cx(
              "block h-full rounded-full forced-colors:bg-[CanvasText]",
              share >= nearly ? "bg-danger-fg" : "bg-primary",
            )}
            style={{ width: `${Math.min(Math.max(share * 100, share > 0 ? 2 : 0), 100)}%` }}
          />
        </span>
      )}
      {children && <p className="text-sm text-fg-muted">{children}</p>}
    </section>
  );
}

// The arch is half as high as the door is wide. A larger radius would take the one at the bottom away.
const doorSizes = {
  sm: "h-8 w-6.5 rounded-t-[0.8125rem] rounded-b-[0.1875rem] text-[0.6875rem]",
  md: "h-10 w-8.5 rounded-t-[1.0625rem] rounded-b-[0.3125rem] text-xs",
  lg: "h-14 w-11.5 rounded-t-[1.4375rem] rounded-b-md text-lg",
  xl: "h-22 w-18.5 rounded-t-[2.3125rem] rounded-b-[0.625rem] text-4xl",
};

/** The first letters of a name's first two words. */
export const initials = (name: string) =>
  name
    .split(/\s+/)
    .map((word) => [...word].find((c) => /[\p{L}\p{N}]/u.test(c)) ?? "")
    .filter(Boolean)
    .slice(0, 2)
    .join("")
    .toUpperCase();

/**
 * A door, for a customer, a project or a firm: the shape of the logo with the first letters of the
 * name. It stands beside the name, so it is decoration.
 */
export function Door({
  name,
  size = "md",
  quiet = false,
}: {
  name: string;
  size?: keyof typeof doorSizes;
  /** In a list, where many stand below each other. */
  quiet?: boolean;
}) {
  return (
    <span
      aria-hidden
      className={cx(
        "inline-grid shrink-0 place-items-center border border-transparent pt-0.5 font-semibold",
        doorSizes[size],
        quiet ? "bg-primary-soft text-primary-fg" : "bg-primary text-on-primary",
      )}
    >
      {initials(name)}
    </span>
  );
}
