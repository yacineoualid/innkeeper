// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Site, SiteService } from "@innkeeper/api";
import { Button, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { cacheTime, cacheTimes, serverHasSite } from "../../lib/sites.ts";

/**
 * Whether a site's server keeps its pages for the next visitors, and for how
 * long (ADR-0032), with a button that has it forget them.
 */
export function PageCache({
  site,
  canManage,
  busy,
  run,
}: {
  site: Site;
  canManage: boolean;
  busy: boolean;
  run: (action: () => Promise<unknown>) => Promise<boolean>;
}) {
  const sites = createClient(SiteService, useTransport());
  // What is chosen and not saved yet.
  const [chosen, setChosen] = useState<number>();
  const [emptied, setEmptied] = useState(false);
  const seconds = chosen ?? site.cacheSeconds;
  const on = site.cacheSeconds > 0;
  if (!canManage) {
    return on ? (
      <p className="text-sm text-fg-muted">
        Pages are kept for the next visitors for {cacheTime(site.cacheSeconds)}.
      </p>
    ) : null;
  }

  async function save(event: FormEvent) {
    event.preventDefault();
    setEmptied(false);
    if (await run(() => sites.setSiteCache({ siteId: site.id, seconds }))) setChosen(undefined);
  }

  // One that was set in another way than here.
  const times = cacheTimes.includes(site.cacheSeconds)
    ? cacheTimes
    : [...cacheTimes, site.cacheSeconds].sort((a, b) => a - b);
  return (
    <form onSubmit={(e) => void save(e)} className="flex flex-col gap-2">
      <div className="flex flex-wrap items-end gap-3">
        <SelectField
          label={`Keep pages of ${site.name} for the next visitors`}
          value={String(seconds)}
          onChange={(e) => setChosen(Number(e.target.value))}
        >
          {times.map((s) => (
            <option key={s} value={s}>
              {s === 0 ? "Off" : `For ${cacheTime(s)}`}
            </option>
          ))}
        </SelectField>
        <Button
          type="submit"
          busy={busy}
          disabled={seconds === site.cacheSeconds}
          aria-label={`Save the page cache of ${site.name}`}
        >
          Save
        </Button>
        {on && (
          <Button
            aria-label={`Empty the page cache of ${site.name}`}
            // The server knows of the cache once it has the site as it is now.
            disabled={busy || !serverHasSite(site)}
            onClick={async () => {
              setEmptied(false);
              setEmptied(await run(() => sites.emptySiteCache({ siteId: site.id })));
            }}
          >
            Empty the cache
          </Button>
        )}
      </div>
      <p className="text-xs text-fg-muted">
        {seconds > 0
          ? `Most visitors then get a page at once, without the site's work. They may see a change up to ${cacheTime(seconds)} later. Whoever is signed in, or has something in a basket, gets their own pages. If the site fails, visitors get the last page that worked, for up to an hour.`
          : "Makes a busy site much faster: the server keeps the pages that are the same for everybody."}
      </p>
      {emptied && (
        <Notice tone="success">The cache is empty. Visitors get the pages as they are now.</Notice>
      )}
    </form>
  );
}
