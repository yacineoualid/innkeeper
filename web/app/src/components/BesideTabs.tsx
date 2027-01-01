// SPDX-License-Identifier: AGPL-3.0-only

import { createContext, type ReactNode, useContext } from "react";
import { createPortal } from "react-dom";

const Place = createContext<HTMLElement | null>(null);

/** Where the frame has room beside the tabs of a page. Null if it has no tabs. */
export const PlaceBesideTabs = Place.Provider;

/**
 * Something that holds for all tabs of a page, such as whose sales they are about. It stands at the end of their
 * line, and above the page if there is none.
 */
export function BesideTabs({ children }: { children: ReactNode }) {
  const place = useContext(Place);
  return place ? createPortal(children, place) : <div className="flex justify-end">{children}</div>;
}
