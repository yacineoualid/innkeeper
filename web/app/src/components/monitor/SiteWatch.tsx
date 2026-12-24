// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { MonitorService, type SiteTraffic } from "@innkeeper/api";
import { Notice, Switch } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime, sentence } from "../../lib/format.ts";
import { formatMilliseconds, milliseconds } from "../../lib/monitor.ts";

/** Whether a site's server checks that it answers, and what it found last. */
export function SiteWatch({ site, canManage }: { site: SiteTraffic; canManage: boolean }) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const [error, setError] = useState<string>();
  const [asked, setAsked] = useState<boolean>();

  async function watch(watched: boolean) {
    setError(undefined);
    setAsked(watched);
    try {
      await createClient(MonitorService, transport).setSiteWatched({
        siteId: site.siteId,
        watched,
      });
      await queryClient.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setAsked(undefined);
    }
  }

  const label = `Check that ${site.name} answers`;
  return (
    <div className="flex flex-col gap-2 border-line border-t pt-4">
      {canManage ? (
        <Switch
          label={label}
          hint="Its server asks for the first page every 5 minutes, and Innkeeper tells you when it does not answer."
          checked={asked ?? site.watched}
          disabled={asked !== undefined}
          onChange={(on) => void watch(on)}
        />
      ) : (
        <p className="font-medium">
          {label}: {site.watched ? "on" : "off"}
        </p>
      )}
      {site.watched && <p className="text-fg-muted">{found(site)}</p>}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

function found(site: SiteTraffic): string {
  const h = site.health;
  if (!h) {
    return "It was not asked yet. Only a site that has a certificate and is open to visitors is.";
  }
  const at = formatTime(h.checkedAt);
  if (h.problem) return `${at}: ${sentence(h.problem)}`;
  return `${at}: it answered in ${formatMilliseconds(milliseconds(h.took))}.`;
}
