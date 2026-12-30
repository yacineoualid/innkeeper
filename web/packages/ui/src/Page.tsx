// SPDX-License-Identifier: Apache-2.0

import { type ReactNode, useId } from "react";
import { cx } from "./cx.ts";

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
  /** What it is, such as "Your card runs out before the next bill". */
  title: string;
  /** What it means, in one sentence. */
  children?: ReactNode;
  icon?: ReactNode;
  /** The button that settles it. Give it the class of needButton. */
  action: ReactNode;
  /** Something less, such as "Remind me tomorrow". */
  aside?: ReactNode;
}

/** The look of the button in what needs somebody: dark on the lamp, in both themes. */
export const needButton =
  "inline-flex min-h-11 min-w-28 items-center justify-center rounded-md border border-transparent bg-on-lamp px-4 py-2 text-sm font-semibold text-white transition-opacity hover:opacity-85 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-on-lamp disabled:opacity-60";

/**
 * What needs somebody, each with what settles it. It is lit, and nothing else on a page is: with
 * nothing to do, there is no lamp, and this is nothing at all.
 */
export function NeedsYou({ needs, label = "Needs you" }: { needs: Need[]; label?: string }) {
  if (needs.length === 0) return null;
  return (
    <section
      aria-label={label}
      className="rounded-xl border border-transparent bg-lamp px-5 text-on-lamp"
    >
      <ul className="divide-y divide-on-lamp/20">
        {needs.map((n) => (
          <li key={n.id} className="flex flex-wrap items-center gap-x-4 gap-y-3 py-4">
            {n.icon && (
              <span aria-hidden className="shrink-0">
                {n.icon}
              </span>
            )}
            <div className="min-w-0 flex-[1_1_16rem]">
              <p className="text-lg font-semibold">{n.title}</p>
              {n.children && <div className="text-sm">{n.children}</div>}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {n.action}
              {n.aside}
            </div>
          </li>
        ))}
      </ul>
    </section>
  );
}

/** One number that says much, with what one has to know to read it. */
export function BigNumber({
  label,
  value,
  children,
}: {
  label: string;
  value: ReactNode;
  /** Such as "210 € more than in November". */
  children?: ReactNode;
}) {
  const id = useId();
  return (
    <section
      aria-labelledby={id}
      className="flex flex-col gap-1 rounded-xl border border-line bg-surface p-5"
    >
      <h3 id={id} className="text-sm font-medium text-fg-muted">
        {label}
      </h3>
      <p className="text-2xl font-semibold tabular-nums">{value}</p>
      {children && <p className="text-sm text-fg-muted">{children}</p>}
    </section>
  );
}

const doorSizes = {
  sm: "h-8 w-6.5 text-[0.6875rem]",
  md: "h-10 w-8.5 text-xs",
  lg: "h-14 w-11.5 text-lg",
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
        "inline-grid shrink-0 place-items-center rounded-t-full rounded-b-sm border border-transparent pt-0.5 font-semibold",
        doorSizes[size],
        quiet ? "bg-primary-soft text-primary-fg" : "bg-primary text-on-primary",
      )}
    >
      {initials(name)}
    </span>
  );
}
