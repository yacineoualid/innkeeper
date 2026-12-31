// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Site, SiteService } from "@innkeeper/api";
import { Button, Card, Field } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { type Backend, routeBackendText } from "../../lib/backends.ts";
import { checkPathPrefix } from "../../lib/sites.ts";
import { AppSelect, chosenBackend } from "./SiteStack.tsx";

/**
 * A site's path routes: path prefixes that go to the project's apps, before
 * the site's own files or app (ADR-0025, decision 4).
 */
export function PathRoutes({
  site,
  apps,
  canManage,
  busy,
  run,
}: {
  site: Site;
  apps: Backend[];
  canManage: boolean;
  busy: boolean;
  run: (action: () => Promise<unknown>) => Promise<boolean>;
}) {
  const sites = createClient(SiteService, useTransport());
  const [prefix, setPrefix] = useState("");
  const [chosenApp, setApp] = useState("");
  const app = chosenBackend(apps, chosenApp);
  const [problem, setProblem] = useState<string>();
  const canAdd = canManage && apps.length > 0;

  async function add(event: FormEvent) {
    event.preventDefault();
    const wanted = prefix.trim();
    const bad = checkPathPrefix(wanted);
    setProblem(bad);
    if (bad) return;
    if (await run(() => sites.addPathRoute({ siteId: site.id, prefix: wanted, ...app?.ref }))) {
      setPrefix("");
    }
  }

  return (
    <Card
      title="Parts that an app answers"
      description="Such as /api: what comes to such a path goes to one of the project's apps, and all else to the site itself."
    >
      <div className="flex flex-col gap-4">
        {site.pathRoutes.length === 0 && (
          <p className="text-fg-muted">
            None.{!canAdd && canManage && " There is no app in this project yet that could."}
          </p>
        )}
        {site.pathRoutes.length > 0 && (
          <ul aria-label={`Path routes of ${site.name}`} className="flex flex-col gap-1 text-sm">
            {site.pathRoutes.map((r) => (
              <li key={r.prefix} className="flex flex-wrap items-center gap-2">
                <span className="font-mono text-xs break-all">{r.prefix}</span>
                <span className="text-xs text-fg-muted">goes to {routeBackendText(r)}</span>
                {canManage && (
                  <Button
                    aria-label={`Remove the path route ${r.prefix}`}
                    disabled={busy}
                    onClick={() =>
                      void run(() => sites.removePathRoute({ siteId: site.id, prefix: r.prefix }))
                    }
                  >
                    Remove
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
        {canAdd && (
          <form onSubmit={add} noValidate className="flex flex-wrap items-end gap-3">
            <Field
              label={`Send a path of ${site.name} to an app`}
              hint="Such as /api: it and the paths under it go to the app, as they are, before the site's own."
              value={prefix}
              onChange={(e) => setPrefix(e.target.value)}
              placeholder="/api"
              error={problem}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
            />
            <AppSelect
              label={`App for the path of ${site.name}`}
              apps={apps}
              value={app?.key ?? ""}
              onChange={setApp}
            />
            <Button type="submit" busy={busy}>
              Add path route
            </Button>
          </form>
        )}
      </div>
    </Card>
  );
}
