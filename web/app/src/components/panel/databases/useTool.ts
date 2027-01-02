// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type DatabaseEngine, DatabaseService } from "@innkeeper/api";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { openInNewTab } from "../../../lib/tabs.ts";

/**
 * Opens phpMyAdmin or Adminer in a new tab, signed in to the project's databases of an engine (ADR-0023). The ticket
 * goes after the URL's #, which browsers do not send to the server.
 */
export function useTool(projectId: string) {
  const transport = useTransport();
  /** Which one was pressed: a database by its ID. */
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<string>();
  // Where the tool waits when the browser blocked the new tab.
  const [blocked, setBlocked] = useState<{ engine: DatabaseEngine; href: string }>();

  async function open(engine: DatabaseEngine, pressed: string) {
    setError(undefined);
    setBlocked(undefined);
    setBusy(pressed);
    try {
      const href = await openInNewTab(async () => {
        const res = await createClient(DatabaseService, transport).openDatabaseTool({
          projectId,
          engine,
        });
        return `${res.url}#${res.ticket}`;
      });
      if (href) setBlocked({ engine, href });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy("");
    }
  }
  return { open, busy, error, blocked, done: () => setBlocked(undefined) };
}
