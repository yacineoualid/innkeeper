// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { InstallationState, type Site, WordPressService } from "@innkeeper/api";
import { Button, Card, Dialog, DialogClose, Notice } from "@innkeeper/ui";
import { Link, useNavigate } from "@tanstack/react-router";
import { Copy } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { atWhen } from "../../../lib/glance.ts";
import { projectPath, siteParams } from "../../../lib/projects.ts";
import { copiesOf } from "../../../lib/siteCopies.ts";
import type { SiteAtAGlance } from "../first/SiteCards.tsx";

/** A place to try things on, beside a WordPress site (ADR-0087): its copies, and a new one. */
export function MakeCopy({
  site,
  sites,
  canManage,
  onChange,
}: {
  site: Site;
  /** All of the project. */
  sites: readonly SiteAtAGlance[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(WordPressService, useTransport());
  const navigate = useNavigate();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const copies = copiesOf(sites, site);
  if (copies.length === 0 && !canManage) return null;

  async function make() {
    setBusy(true);
    setError(undefined);
    try {
      const made = (await client.copyWordPress({ siteId: site.id })).site;
      await onChange();
      if (made) await navigate({ to: projectPath, params: siteParams(made) });
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <Card title="Try it on a copy first">
      <div className="flex flex-col gap-4">
        <p className="max-w-prose text-fg-muted">
          A new theme, a large update: try it where nobody sees it. A copy sends no mail and charges
          nobody, and what you have changed there comes to {site.name} with one click.
        </p>
        {copies.length > 0 && (
          <ul
            aria-label={`Copies of ${site.name}`}
            className="divide-y divide-line border-y border-line"
          >
            {copies.map(({ site: copy }) => (
              <li key={copy.id} className="flex flex-wrap justify-between gap-x-4 gap-y-1 py-2.5">
                <Link
                  to={projectPath}
                  params={siteParams(copy)}
                  className="font-medium underline underline-offset-4 [overflow-wrap:anywhere]"
                >
                  {copy.name}
                </Link>
                <span className="text-fg-muted">
                  {copy.copy?.madeAt
                    ? `made ${atWhen(timestampDate(copy.copy.madeAt))}`
                    : copy.installation?.state === InstallationState.FAILED
                      ? "could not be made"
                      : "is being made"}
                </span>
              </li>
            ))}
          </ul>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        {canManage && (
          <div>
            <Dialog
              title={`Make a copy of ${site.name}?`}
              description="It takes about as long as a backup does, and the site goes on meanwhile."
              trigger={
                <Button busy={busy}>
                  <Copy aria-hidden size={14} />
                  {copies.length > 0 ? "Make another copy" : "Make a copy"}
                </Button>
              }
              footer={
                <>
                  <DialogClose asChild>
                    <Button>Cancel</Button>
                  </DialogClose>
                  <DialogClose asChild>
                    <Button variant="primary" onClick={() => void make()}>
                      Make a copy
                    </Button>
                  </DialogClose>
                </>
              }
            >
              <p>
                It is a site of its own, with all files and the whole database. So it takes as much
                room as {site.name} does, and counts as a site and a database of your plan. Remove
                it when you no longer need it.
              </p>
            </Dialog>
          </div>
        )}
      </div>
    </Card>
  );
}
