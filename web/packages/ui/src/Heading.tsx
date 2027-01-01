// SPDX-License-Identifier: Apache-2.0

import { type ComponentProps, createContext, type ReactNode, useContext } from "react";

/** Of which level a heading is at some place. The page itself has the first. */
const Level = createContext(2);

/** What is in it stands under the heading before it. */
export function Under({ children }: { children: ReactNode }) {
  return <Level value={useContext(Level) + 1}>{children}</Level>;
}

/**
 * A heading of the level that belongs where it stands. Whoever goes through a page by its headings, as with a
 * screen reader, finds no gap in them, wherever a piece is used.
 */
export function Heading(heading: ComponentProps<"h2">) {
  const Tag = `h${Math.min(6, useContext(Level))}` as "h2";
  return <Tag {...heading} />;
}
