// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { Heading } from "./Heading.tsx";

/** What was set up once, each in a sentence with its own way to change it. No form is open that nobody asked for. */
export function Rules({ label, children }: { label: string; children: ReactNode }) {
  return (
    <ul
      aria-label={label}
      className="divide-y divide-line rounded-xl border border-line bg-surface px-4 text-sm sm:px-5"
    >
      {children}
    </ul>
  );
}

/** One of them. */
export function Rule({
  name,
  holds,
  children,
  action,
  below,
}: {
  /** What it is about, in a few words. */
  name: string;
  /** What holds now, as a sentence. */
  holds: ReactNode;
  /** What that means, or why it matters. */
  children?: ReactNode;
  /** A button that opens what changes it, or a switch. */
  action?: ReactNode;
  /** What needs all of the width, such as a list of what is meant. */
  below?: ReactNode;
}) {
  return (
    <li className="flex flex-wrap items-center justify-between gap-x-5 gap-y-3 py-4">
      <div className="min-w-0 flex-[1_1_16rem]">
        <Heading className="text-fg-muted">{name}</Heading>
        <div className="text-base font-medium [overflow-wrap:anywhere]">{holds}</div>
        {children && <div className="text-fg-muted [overflow-wrap:anywhere]">{children}</div>}
      </div>
      {action}
      {below && <div className="min-w-0 basis-full">{below}</div>}
    </li>
  );
}
