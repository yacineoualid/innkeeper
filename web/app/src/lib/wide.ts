// SPDX-License-Identifier: AGPL-3.0-only

import { useSyncExternalStore } from "react";

// As Tailwind's "lg": there is room for the menu beside the page from there on.
const query = "(min-width: 64rem)";

/** Whether the menu stands beside the page. On a phone, it is in a bar at the bottom. */
export function useWide(): boolean {
  return useSyncExternalStore(
    (changed) => {
      const media = window.matchMedia?.(query);
      media?.addEventListener("change", changed);
      return () => media?.removeEventListener("change", changed);
    },
    // Where nobody can say, such as in a test, there is room.
    () => window.matchMedia?.(query).matches ?? true,
  );
}
