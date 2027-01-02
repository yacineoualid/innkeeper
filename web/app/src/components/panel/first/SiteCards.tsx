// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Site, WordPressService } from "@innkeeper/api";
import { Badge, Button, buttonClasses, Heading, Menu, MenuItem, Trend } from "@innkeeper/ui";
import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowUp, Ellipsis, ExternalLink, FolderOpen, History, PanelsTopLeft } from "lucide-react";
import {
  addressOf,
  byTrouble,
  describeTrend,
  isStuck,
  type SiteStatus,
} from "../../../lib/glance.ts";
import { projectPath, sectionParams, siteParams } from "../../../lib/projects.ts";
import { wordPressUpdates } from "../../../lib/wordpress.ts";
import { EditInWordPress, IntoWordPressNotice, useIntoWordPress } from "./IntoWordPress.tsx";
import { SiteLetter, SitePicture } from "./SitePicture.tsx";

/** A site with how it is, and how often somebody opened a page of it in each of the last 14 days. */
export interface SiteAtAGlance {
  site: Site;
  is: SiteStatus;
  views: number[];
}

/** From this many on, they stand in a list: more pictures than that take long to draw, and to look through. */
const many = 7;

/** A customer's sites: one across the page, a few with their pictures, and many in a list. */
export function SiteCards({ sites, canManage }: { sites: SiteAtAGlance[]; canManage: boolean }) {
  const [only] = sites;
  // A list, also of one: whoever has it read to them hears that there are no more.
  if (sites.length === 1 && only) {
    return (
      <ul aria-label="Sites">
        <li>
          <OneSite {...only} canManage={canManage} />
        </li>
      </ul>
    );
  }
  if (sites.length >= many) return <ManySites sites={sites} canManage={canManage} />;
  return (
    <ul
      aria-label="Sites"
      className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,18.5rem),1fr))] gap-4.5"
    >
      {sites.map((s) => (
        <li key={s.site.id} className="flex">
          <FewSites {...s} canManage={canManage} />
        </li>
      ))}
    </ul>
  );
}

const heading = "font-semibold underline-offset-4 [overflow-wrap:anywhere]";

/** Its name, which leads to its page. */
function Name({ site, className }: { site: Site; className: string }) {
  return (
    <Heading className={className}>
      <Link to={projectPath} params={siteParams(site)} className="hover:underline">
        {site.name}
      </Link>
    </Heading>
  );
}

/** Where people find it. A site that is closed or not made yet has an address, too, but nothing to see there. */
function Address({ site, is }: { site: Site; is: SiteStatus }) {
  const address = addressOf(site);
  if (site.copy) {
    return (
      <p className="text-sm text-fg-muted [overflow-wrap:anywhere]">
        A copy of {site.copy.ofSiteName}, to try things on
      </p>
    );
  }
  if (!address) return <p className="text-sm text-fg-muted">No address yet</p>;
  const seen = is.how === "up" || is.how === "ready" || is.how === "down";
  return seen ? (
    <a
      href={`https://${address}/`}
      target="_blank"
      rel="noreferrer"
      className="text-sm text-fg-muted underline underline-offset-4 [overflow-wrap:anywhere]"
    >
      {address}
    </a>
  ) : (
    <p className="text-sm text-fg-muted [overflow-wrap:anywhere]">{address}</p>
  );
}

const views24 = (views: readonly number[]) => (views.at(-1) ?? 0).toLocaleString();

/** What people do most with a site: write in WordPress, look at an app, or open the files of the others. */
function MainButton({
  site,
  is,
  into,
  canManage,
  primary = false,
  className,
}: {
  site: Site;
  is: SiteStatus;
  into: ReturnType<typeof useIntoWordPress>;
  canManage: boolean;
  primary?: boolean;
  className?: string;
}) {
  const variant = primary ? "primary" : "secondary";
  // What does not work is mended on its page: there it says why, and has the way back.
  if (isStuck(is)) {
    return (
      <Link
        to={projectPath}
        params={siteParams(site)}
        // The lamp above leads there, too.
        className={`${buttonClasses()} ${className ?? ""}`}
        aria-label={`Look at it: ${site.name}`}
      >
        Look at it
      </Link>
    );
  }
  if (site.wordpress && canManage && !site.installation) {
    return <EditInWordPress site={site} into={into} variant={variant} className={className} />;
  }
  return (
    <Link
      to={projectPath}
      params={siteParams(site)}
      className={`${buttonClasses({ variant })} ${className ?? ""}`}
      aria-label={`All about it: ${site.name}`}
    >
      All about it
    </Link>
  );
}

/** What else can be done with a site, behind three dots. */
function MoreMenu({ site, is, canManage }: { site: Site; is: SiteStatus; canManage: boolean }) {
  const navigate = useNavigate();
  const address = addressOf(site);
  return (
    <Menu
      align="end"
      trigger={
        <Button aria-label={`More for ${site.name}`} className="px-3">
          <Ellipsis aria-hidden size={18} />
        </Button>
      }
    >
      <MenuItem
        icon={<PanelsTopLeft size={16} />}
        onSelect={() => void navigate({ to: projectPath, params: siteParams(site) })}
      >
        All about it
      </MenuItem>
      {address && (is.how === "up" || is.how === "ready" || is.how === "down") && (
        <MenuItem
          icon={<ExternalLink size={16} />}
          onSelect={() => window.open(`https://${address}/`, "_blank", "noopener,noreferrer")}
        >
          Open it
        </MenuItem>
      )}
      <MenuItem
        icon={<FolderOpen size={16} />}
        onSelect={() =>
          void navigate({ to: projectPath, params: sectionParams(site.projectId, "files") })
        }
      >
        Open its files
      </MenuItem>
      {canManage && (
        <MenuItem
          icon={<History size={16} />}
          onSelect={() =>
            void navigate({ to: projectPath, params: sectionParams(site.projectId, "backups") })
          }
        >
          Go back to an earlier day
        </MenuItem>
      )}
    </Menu>
  );
}

const Status = ({ is }: { is: SiteStatus }) => (
  <span className="shrink-0">
    <Badge tone={is.tone}>{is.label}</Badge>
  </span>
);

/** One site has the whole width, and says at once what there is to do. */
function OneSite({ site, is, views, canManage }: SiteAtAGlance & { canManage: boolean }) {
  const into = useIntoWordPress(site);
  const address = addressOf(site);
  return (
    <article className="flex flex-wrap overflow-hidden rounded-xl border border-line bg-surface">
      <div className="flex min-w-0 flex-[1_1_24rem] bg-track">
        <SitePicture tall site={site} is={is} />
      </div>
      <div className="flex min-w-0 flex-[1_1_22rem] flex-col gap-5 p-5 sm:p-6">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <Name site={site} className={`text-xl ${heading}`} />
            <Address site={site} is={is} />
          </div>
          <Status is={is} />
        </div>
        <div className="flex items-end justify-between gap-5">
          <div>
            <p className="text-3xl font-semibold tabular-nums">{views24(views)}</p>
            <p className="text-sm text-fg-muted">page views in 24 hours</p>
          </div>
          <Trend values={views} label={describeTrend(views)} className="w-44 min-w-0" />
        </div>
        {canManage && site.wordpress && is.how === "up" && <UpdatesThere site={site} />}
        <IntoWordPressNotice into={into} />
        <div className="mt-auto flex flex-wrap gap-2.5">
          <MainButton
            site={site}
            is={is}
            into={into}
            canManage={canManage}
            primary
            className="flex-1"
          />
          {address && (is.how === "up" || is.how === "ready") && (
            <a
              href={`https://${address}/`}
              target="_blank"
              rel="noreferrer"
              // On a phone, its address above is enough.
              className={`${buttonClasses()} flex-1 max-sm:hidden`}
            >
              Open it
            </a>
          )}
          <MoreMenu site={site} is={is} canManage={canManage} />
        </div>
      </div>
    </article>
  );
}

/** That there are updates, for whoever has one site: its server is asked, which runs the site's code. */
function UpdatesThere({ site }: { site: Site }) {
  const { data } = useQuery(
    WordPressService.method.readWordPress,
    { siteId: site.id },
    { staleTime: 5 * 60_000, refetchOnWindowFocus: false, retry: false },
  );
  const n = data?.wordpress ? wordPressUpdates(data.wordpress).length : 0;
  if (n === 0) return null;
  return (
    <p className="flex items-center gap-2.5 text-sm">
      <ArrowUp aria-hidden size={18} className="shrink-0 text-fg-muted" />
      <span className="flex-1">{n === 1 ? "An update is there" : `${n} updates are there`}</span>
      <Link
        to={projectPath}
        params={siteParams(site)}
        className="font-semibold text-primary-fg underline-offset-4 hover:underline"
      >
        Look at {n === 1 ? "it" : "them"}
      </Link>
    </p>
  );
}

function FewSites({ site, is, views, canManage }: SiteAtAGlance & { canManage: boolean }) {
  const into = useIntoWordPress(site);
  return (
    <article className="flex min-w-0 flex-1 flex-col overflow-hidden rounded-xl border border-line bg-surface">
      <SitePicture site={site} is={is} />
      <div className="flex flex-1 flex-col gap-3.5 p-4.5">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <Name site={site} className={`text-lg ${heading}`} />
            <Address site={site} is={is} />
          </div>
          <Status is={is} />
        </div>
        <div className="flex items-end justify-between gap-4">
          <div>
            <p className="text-2xl font-semibold tabular-nums">{views24(views)}</p>
            <p className="text-sm text-fg-muted">page views in 24 hours</p>
          </div>
          <Trend values={views} label={describeTrend(views)} className="w-36 min-w-0" />
        </div>
        <IntoWordPressNotice into={into} />
        <div className="mt-auto flex gap-2">
          <MainButton site={site} is={is} into={into} canManage={canManage} className="flex-1" />
          <MoreMenu site={site} is={is} canManage={canManage} />
        </div>
      </div>
    </article>
  );
}

/** Many sites, each a line. What does not work is on top. */
function ManySites({ sites, canManage }: { sites: SiteAtAGlance[]; canManage: boolean }) {
  return (
    <ul
      aria-label="Sites"
      className="divide-y divide-line rounded-xl border border-line bg-surface px-4 sm:px-5"
    >
      {[...sites].sort(byTrouble).map((s) => (
        <ManyRow key={s.site.id} {...s} canManage={canManage} />
      ))}
    </ul>
  );
}

function ManyRow({ site, is, views, canManage }: SiteAtAGlance & { canManage: boolean }) {
  const into = useIntoWordPress(site);
  return (
    <li className="flex flex-col gap-2 py-2.5">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <SiteLetter site={site} />
        <div className="min-w-0 flex-1 basis-40">
          <Name site={site} className={heading} />
          <Address site={site} is={is} />
        </div>
        <span className="max-sm:order-2 sm:w-36">
          <Status is={is} />
        </span>
        <span className="text-end font-semibold tabular-nums max-sm:order-2 max-sm:ms-auto sm:w-12">
          <span>{is.how === "closed" || is.how === "copy" ? "–" : views24(views)}</span>
          <span className="sr-only"> page views in 24 hours</span>
        </span>
        <Trend values={views} label={describeTrend(views)} className="w-24 max-sm:order-2" />
        <span className="ms-auto flex gap-2 sm:w-54">
          <MainButton
            site={site}
            is={is}
            into={into}
            canManage={canManage}
            // On a phone, its name leads to the page that has this, too.
            className="flex-1 max-sm:hidden"
          />
          <MoreMenu site={site} is={is} canManage={canManage} />
        </span>
      </div>
      <IntoWordPressNotice into={into} />
    </li>
  );
}
