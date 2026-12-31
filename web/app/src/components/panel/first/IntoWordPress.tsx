// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Site, WordPressService } from "@innkeeper/api";
import { Button, type ButtonVariant, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { useCurrentUser } from "../../../lib/session.ts";
import { openInNewTab } from "../../../lib/tabs.ts";
import { signInAddress } from "../../../lib/wordpress.ts";

/**
 * Signs this browser in to a site's WordPress, in a new tab. Who that is there is chosen by the name of whoever
 * clicks, or it is the first administrator: the page about what the site runs has them all.
 */
export function useIntoWordPress(site: Site) {
  const me = useCurrentUser().data?.user?.name;
  const client = createClient(WordPressService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  // Where the dashboard waits when the browser blocked the new tab.
  const [blocked, setBlocked] = useState<string>();

  async function enter() {
    setBusy(true);
    setError(undefined);
    setBlocked(undefined);
    try {
      setBlocked(
        await openInNewTab(async () => {
          const { wordpress: wp, preparing } = await client.readWordPress({ siteId: site.id });
          if (preparing)
            throw new Error("The server gets ready for WordPress. Try again in a minute.");
          const who = wp?.administrators.find((a) => a.displayName === me) ?? wp?.administrators[0];
          if (!who) throw new Error("Nobody in this WordPress may do everything in it.");
          return signInAddress(
            await client.signInToWordPress({ siteId: site.id, login: who.login }),
          );
        }),
      );
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return { enter, busy, error, blocked, done: () => setBlocked(undefined) };
}

/** What came of it, if the dashboard did not just open. */
export function IntoWordPressNotice({
  into,
}: {
  into: Pick<ReturnType<typeof useIntoWordPress>, "error" | "blocked" | "done">;
}) {
  if (into.error) return <Notice tone="danger">{into.error}</Notice>;
  if (!into.blocked) return null;
  return (
    <Notice tone="info">
      Your browser blocked the new tab. Within a minute,{" "}
      <a
        href={into.blocked}
        target="_blank"
        rel="noopener noreferrer"
        className="font-medium text-primary-fg underline underline-offset-2"
        onClick={into.done}
      >
        sign in here
      </a>
      .
    </Notice>
  );
}

export function EditInWordPress({
  site,
  into,
  variant = "secondary",
  className,
}: {
  site: Site;
  into: ReturnType<typeof useIntoWordPress>;
  variant?: ButtonVariant;
  className?: string;
}) {
  return (
    <Button
      variant={variant}
      busy={into.busy}
      className={className}
      aria-label={`Edit in WordPress: ${site.name}`}
      onClick={() => void into.enter()}
    >
      Edit in WordPress
    </Button>
  );
}
