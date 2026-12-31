// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { createQueryOptions, useTransport } from "@connectrpc/connect-query";
import { type Site, WordPressService } from "@innkeeper/api";
import { Button, type ButtonVariant, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { useCurrentUser } from "../../../lib/session.ts";
import { openInNewTab } from "../../../lib/tabs.ts";
import { isBusy, signInAddress } from "../../../lib/wordpress.ts";

/**
 * Signs this browser in to a site's WordPress, in a new tab. Who that is there is chosen by the name of whoever
 * clicks, or it is the first administrator: the page about what the site runs has them all.
 */
export function useIntoWordPress(site: Site) {
  const me = useCurrentUser().data?.user?.name;
  const transport = useTransport();
  const queries = useQueryClient();
  const client = createClient(WordPressService, transport);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  // Where the dashboard waits when the browser blocked the new tab.
  const [blocked, setBlocked] = useState<string>();

  /**
   * Who is in it. The page asks for that as well, and a server reads a project's sites one at a time: so this takes
   * the page's answer, or waits for it, and asks only if there is none.
   */
  const read = (fresh: boolean) =>
    queries.fetchQuery({
      ...createQueryOptions(
        WordPressService.method.readWordPress,
        { siteId: site.id },
        { transport },
      ),
      staleTime: (query) => (fresh || query.state.data?.preparing ? 0 : 5 * 60_000),
      retry: (count, e) => isBusy(e) && count < 15,
      retryDelay: 2_000,
    });

  async function address(fresh: boolean): Promise<string> {
    const { wordpress: wp, preparing } = await read(fresh);
    if (preparing) throw new Error("The server gets ready for WordPress. Try again in a minute.");
    const who = wp?.administrators.find((a) => a.displayName === me) ?? wp?.administrators[0];
    if (!who) throw new Error("Nobody in this WordPress may do everything in it.");
    try {
      return signInAddress(await client.signInToWordPress({ siteId: site.id, login: who.login }));
    } catch (e) {
      // They may have gone since the page asked.
      if (!fresh && ConnectError.from(e).code === Code.NotFound) return address(true);
      throw e;
    }
  }

  async function enter() {
    setBusy(true);
    setError(undefined);
    setBlocked(undefined);
    try {
      setBlocked(await openInNewTab(() => address(false)));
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
