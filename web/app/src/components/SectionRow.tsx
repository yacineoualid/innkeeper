// SPDX-License-Identifier: AGPL-3.0-only

import { type ReactNode, useEffect, useRef } from "react";

/** The look of a link to a section in the row. */
export const sectionClasses = (current: boolean) =>
  `block whitespace-nowrap border-b-2 px-3 py-2 text-sm font-medium focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus ${
    current
      ? "border-primary text-fg"
      : "border-transparent text-fg-muted hover:border-line-strong hover:text-fg"
  }`;

/** The sections of a page: a link in each list item. On a phone, the row scrolls by itself. */
export function SectionRow({
  label,
  current,
  bare = false,
  children,
}: {
  label: string;
  /** The open section. */
  current: string | undefined;
  /** The line below it is that of what it is in, with something beside it. */
  bare?: boolean;
  children: ReactNode;
}) {
  const nav = useRef<HTMLElement>(null);
  // On a phone, the open one may be out of sight in the row. The page itself stays where it is.
  // biome-ignore lint/correctness/useExhaustiveDependencies: again for each section
  useEffect(() => {
    const row = nav.current;
    const link = row?.querySelector<HTMLElement>("[aria-current]");
    if (!row || !link) return;
    const [r, l] = [row.getBoundingClientRect(), link.getBoundingClientRect()];
    if (l.right > r.right) row.scrollLeft += l.right - r.right;
    if (l.left < r.left) row.scrollLeft -= r.left - l.left;
  }, [current]);
  return (
    <nav
      ref={nav}
      aria-label={label}
      className={`overflow-x-auto ${bare ? "-mb-px" : "border-b border-line"}`}
    >
      <ul className="flex gap-1">{children}</ul>
    </nav>
  );
}
