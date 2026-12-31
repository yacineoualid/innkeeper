// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Mailbox, MailService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { openInNewTab } from "../../../lib/tabs.ts";

/** Opens a mailbox in webmail without its password (ADR-0039), in a tab of its own. */
export function useWebmail(mailbox: Mailbox): {
  open: () => void;
  opening: boolean;
  /** What came between, or the way there if the browser opened no tab. */
  said: ReactNode;
} {
  const transport = useTransport();
  const [opening, setOpening] = useState(false);
  const [problem, setProblem] = useState<string>();
  // Where the webmail waits when the browser blocked the new tab.
  const [blocked, setBlocked] = useState<string>();

  async function open() {
    setProblem(undefined);
    setBlocked(undefined);
    setOpening(true);
    try {
      const href = await openInNewTab(async () => {
        const res = await createClient(MailService, transport).openMailbox({
          mailboxId: mailbox.id,
        });
        return `${res.url}#${res.ticket}`;
      });
      if (href) setBlocked(href);
    } catch (e) {
      setProblem(errorMessage(e));
    } finally {
      setOpening(false);
    }
  }

  const said = blocked ? (
    <Notice tone="info">
      Your browser did not open a new tab.{" "}
      <a
        href={blocked}
        target="_blank"
        rel="noopener noreferrer"
        className="font-medium underline underline-offset-4"
        onClick={() => setBlocked(undefined)}
      >
        Open the webmail of {mailbox.address}
      </a>{" "}
      within a minute, or try again.
    </Notice>
  ) : problem ? (
    <Notice tone="danger">{problem}</Notice>
  ) : null;
  return { open: () => void open(), opening, said };
}
