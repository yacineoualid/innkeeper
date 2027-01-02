// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Site, type WordPressCare, WordPressService } from "@innkeeper/api";
import { Button, Card, Notice, Switch, TextArea } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { pathsIn } from "../../../lib/tried.ts";

/** How a site's WordPress is cared for: updates at night, known holes, and pages to look at (ADR-0088, ADR-0089). */
export function UpdatesCare({ site, canManage }: { site: Site; canManage: boolean }) {
  const read = useQuery(WordPressService.method.readWordPressTry, { siteId: site.id });
  if (read.error) return <Notice tone="danger">{errorMessage(read.error)}</Notice>;
  const care = read.data?.care;
  if (!care) return <p className="text-fg-muted">Loading…</p>;
  return <Care site={site} care={care} canManage={canManage} onChange={read.refetch} />;
}

function Care({
  site,
  care,
  canManage,
  onChange,
}: {
  site: Site;
  care: WordPressCare;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(WordPressService, useTransport());
  const [pages, setPages] = useState(care.pages.join("\n"));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const named = pathsIn(pages);
  const changed = named.join("\n") !== care.pages.join("\n");

  const now = { atNight: care.atNight, closesHoles: care.closesHoles, pages: care.pages };
  async function save(next: Partial<typeof now>) {
    setBusy(true);
    setError(undefined);
    try {
      await client.setWordPressCare({ siteId: site.id, care: { ...now, ...next } });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <Card title="At night">
        <div className="flex flex-col gap-3">
          <Switch
            label="Try updates at night, and make those that make nothing worse"
            checked={care.atNight}
            disabled={!canManage || busy}
            onChange={(atNight) => void save({ atNight })}
          />
          <p className="max-w-prose text-fg-muted">
            Between one and five in the morning, a copy of {site.name} is made and the updates are
            tried there. What makes none of its pages worse comes to {site.name}, which is kept as
            it was for 7 days. In the morning, an email says what was done, and what stayed out and
            why.
          </p>
        </div>
      </Card>
      <Card title="Known holes">
        <div className="flex flex-col gap-3">
          <Switch
            label="Close holes that anybody can use, within the hour"
            checked={care.closesHoles || care.closesEverywhere}
            disabled={!canManage || busy || care.closesEverywhere}
            onChange={(closesHoles) => void save({ closesHoles })}
          />
          <p className="max-w-prose text-fg-muted">
            {care.closesEverywhere && "Your host has turned this on for all sites. "}
            Programs look for sites with such holes, often within a day. So the update that closes
            one does not wait for the night. It is tried on a copy first, too, and nothing else is
            updated with it. An email says what was closed, or why it could not be.
          </p>
        </div>
      </Card>
      <Card title="Pages that matter">
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            void save({ pages: named });
          }}
        >
          <p className="max-w-prose text-fg-muted">
            These are looked at before and after, by themselves: the home page, the shop with its
            basket and checkout, pages with a form, what the menus lead to, and what you worked on
            last. Is there another one that must not break?
          </p>
          <TextArea
            label="More pages"
            hint="One in each line, such as /offers/. Ten are the most."
            rows={4}
            value={pages}
            disabled={!canManage}
            onChange={(e) => setPages(e.target.value)}
          />
          {canManage && (
            <div>
              <Button type="submit" busy={busy} disabled={!changed}>
                Save the pages
              </Button>
            </div>
          )}
        </form>
      </Card>
      {error && <Notice tone="danger">{error}</Notice>}
      <p className="text-fg-muted">
        Do you look after several?{" "}
        <Link to="/panel/wordpress" className="underline underline-offset-4">
          All your WordPress sites in one list
        </Link>
      </p>
    </>
  );
}
