// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Site,
  SiteFilterMode,
  SiteFilterSchema,
  SiteKind,
  SiteRulesSchema,
  SiteService,
} from "@innkeeper/api";
import { Button, Card, Notice, Switch, textLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { projectPath, siteParams } from "../../../lib/projects.ts";
import { serverHasSite } from "../../../lib/sites.ts";
import { SiteSignIns } from "../../guard/SiteSignIns.tsx";

/** Of how many sites the switches are there at once: each asks the server for what it did. */
const atOnce = 4;

/** What keeps others out of the sites of a project: a switch for each. */
export function KeepOut({ sites, canManage }: { sites: Site[]; canManage: boolean }) {
  const [all, setAll] = useState(false);
  const there = sites.filter(serverHasSite);
  if (there.length === 0) return null;
  const shown = all ? there : there.slice(0, atOnce);
  return (
    <Card title="What keeps others out">
      <div className="flex flex-col gap-4 text-sm">
        <ul aria-label="What keeps others out" className="flex flex-col divide-y divide-line">
          {shown.map((s) => (
            <li key={s.id} className="flex flex-col gap-4 py-4 first:pt-0 last:pb-0">
              <Attacks site={s} canManage={canManage} />
              {s.wordpress && <SiteSignIns siteId={s.id} name={s.name} canManage={canManage} />}
            </li>
          ))}
        </ul>
        {there.length > shown.length && (
          <div>
            <Button onClick={() => setAll(true)}>
              Show the other {there.length - shown.length} sites
            </Button>
          </div>
        )}
      </div>
    </Card>
  );
}

/** Whether what looks like an attack on a site is refused, and how often that was. */
function Attacks({ site, canManage }: { site: Site; canManage: boolean }) {
  const transport = useTransport();
  const { data, refetch } = useQuery(
    SiteService.method.getSiteRules,
    { siteId: site.id },
    { retry: false },
  );
  const rules = data?.rules ?? create(SiteRulesSchema);
  const mode = rules.filter?.mode ?? SiteFilterMode.UNSPECIFIED;
  const on = mode !== SiteFilterMode.UNSPECIFIED;
  const attacks = useQuery(
    SiteService.method.listSiteAttacks,
    { siteId: site.id },
    { enabled: on, retry: false },
  ).data?.attacks;
  const [asked, setAsked] = useState<boolean>();
  const [error, setError] = useState<string>();
  // The server itself answers for a static site: there is no program to attack, unless a path leads to one.
  const nothing = site.kind === SiteKind.STATIC && site.pathRoutes.length === 0 && !on;
  if (!data || nothing) return null;

  async function set(refuse: boolean) {
    if (!data) return;
    setAsked(refuse);
    setError(undefined);
    try {
      await createClient(SiteService, transport).setSiteRules({
        siteId: site.id,
        rules: {
          ...rules,
          filter: create(SiteFilterSchema, {
            mode: refuse ? SiteFilterMode.REFUSE : SiteFilterMode.UNSPECIFIED,
            exceptions: rules.filter?.exceptions ?? [],
          }),
        },
        version: data.version,
      });
      await refetch();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setAsked(undefined);
    }
  }

  const refuses = mode === SiteFilterMode.REFUSE;
  const n = attacks?.reduce((sum, a) => sum + a.times, 0) ?? 0;
  const count = n.toLocaleString("en");
  const says = !on
    ? "Off"
    : !attacks
      ? refuses
        ? "On"
        : "It only tells of them"
      : refuses
        ? `${n === 0 ? "None" : count} in the last seven days`
        : `It only tells of them: ${n === 0 ? "none" : count} in the last seven days`;
  return (
    <div className="flex flex-col gap-1.5">
      {canManage ? (
        <Switch
          label={`Refuse attacks on ${site.name}`}
          hint={says}
          checked={asked ?? refuses}
          disabled={asked !== undefined}
          onChange={(to) => void set(to)}
        />
      ) : (
        <p>
          <span className="font-medium">Refuse attacks on {site.name}: </span>
          {says}
        </p>
      )}
      {n > 0 && (
        <p>
          <Link to={projectPath} params={siteParams(site, "filter")} className={textLink}>
            See them<span className="sr-only">: attacks on {site.name}</span>
          </Link>
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}
