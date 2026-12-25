// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Site, SiteService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { ExternalLink } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { closedSiteAddress, serverHasSite } from "../../lib/sites.ts";
import { openInNewTab } from "../../lib/tabs.ts";

/**
 * A button that opens a site which is closed to visitors in a new tab, and
 * lets this browser in to it (ADR-0027, decision 4). The key goes after the
 * address's #, which browsers do not send to the server.
 */
export function OpenClosedSite({
  site,
  domain = "",
  label,
}: {
  site: Site;
  /** One of the site's domains or its preview; empty for the one it is at. */
  domain?: string;
  label: string;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  // Where the site waits when the browser blocked the new tab.
  const [blocked, setBlocked] = useState<string>();
  const name = domain || site.name;

  async function open() {
    setBusy(true);
    setError(undefined);
    setBlocked(undefined);
    try {
      setBlocked(
        await openInNewTab(async () =>
          closedSiteAddress(
            await createClient(SiteService, transport).openLockedSite({ siteId: site.id, domain }),
          ),
        ),
      );
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <Button
        busy={busy}
        // The key fits once the server has the site as it is now.
        disabled={!serverHasSite(site)}
        aria-label={`${label}: ${name}`}
        onClick={() => void open()}
      >
        <ExternalLink aria-hidden size={14} />
        {label}
      </Button>
      {blocked && (
        <Notice tone="info">
          Your browser blocked the new tab.{" "}
          <a
            href={blocked}
            target="_blank"
            rel="noopener noreferrer"
            className="font-medium text-primary-fg underline underline-offset-2"
            onClick={() => setBlocked(undefined)}
          >
            Open {name}
          </a>
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </>
  );
}

/** What to do with a site that is closed to visitors: look at it, and open it to everyone. */
export function ClosedSiteActions({
  site,
  label,
  onChange,
}: {
  site: Site;
  /** What the first button says, such as "Open and set up". */
  label: string;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function openToEveryone() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(SiteService, transport).setSiteLock({ siteId: site.id, locked: false });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-wrap items-start gap-2">
      <OpenClosedSite site={site} label={label} />
      <Button
        busy={busy}
        aria-label={`Open to everyone: ${site.name}`}
        onClick={() => void openToEveryone()}
      >
        Open to everyone
      </Button>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}
