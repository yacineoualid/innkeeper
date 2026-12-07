// SPDX-License-Identifier: AGPL-3.0-only

import { useLocation } from "@tanstack/react-router";

/**
 * The token in the URL fragment (#token=…) of a setup, invitation or
 * recovery link. The fragment is never sent to a server. Reading it through
 * the router also sees a link opened in a tab that already shows the page.
 */
export function useFragmentToken(): string {
  const hash = useLocation({ select: (l) => l.hash });
  return new URLSearchParams(hash.replace(/^#/, "")).get("token") ?? "";
}
