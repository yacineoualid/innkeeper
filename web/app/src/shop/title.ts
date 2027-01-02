// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect } from "react";

/** What the tab of the browser says: what is on the page, and whose it is as soon as that is known. */
export function useTitle(title: string | undefined, host: string | undefined) {
  useEffect(() => {
    if (title) document.title = host ? `${title} – ${host}` : title;
  }, [title, host]);
}
