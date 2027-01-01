// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type ContainerApp,
  ContainerAppService,
  ProcessState,
  type Site,
  SiteKind,
  SiteService,
} from "@innkeeper/api";
import { Button, buttonClasses, LitDoor, Notice, Steps, tileClasses } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { FolderOpen, LayoutGrid, PenLine, UserPlus } from "lucide-react";
import type { ReactNode } from "react";
import { comesByItself, type Making, makingOf, titleFor } from "../../../lib/adding.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { projectPath, sectionParams, siteParams } from "../../../lib/projects.ts";
import { serverHasSite } from "../../../lib/sites.ts";
import { ClosedSiteActions, OpenClosedSite } from "../ClosedSite.tsx";
import { IntoWordPressNotice, useIntoWordPress } from "../first/IntoWordPress.tsx";
import { InstallationProgress } from "../InstallationProgress.tsx";
import { ShowDomain } from "../ShowDomain.tsx";
import { toShow } from "../SiteAddress.tsx";
import { BringFiles, useStillNew, WhatCame } from "./BringFiles.tsx";
import { LeadHere } from "./LeadHere.tsx";

/** How long lies between two looks at whether a domain leads here by now. */
const eachMinute = 60_000;

/** The app in a container that answers for a site, as long as it matters. */
function useApp(site: Site): ContainerApp | undefined {
  const { data } = useQuery(
    ContainerAppService.method.listContainerApps,
    { projectId: site.projectId },
    {
      enabled: !!site.appContainer,
      retry: false,
      refetchInterval: (query) =>
        query.state.data?.apps.find((a) => a.id === site.appContainer?.appId)?.state ===
        ProcessState.READY
          ? false
          : 3_000,
    },
  );
  return data?.apps.find((a) => a.id === site.appContainer?.appId);
}

/** Has the site's server ask it for its first page, until it answers over HTTPS: so it gets its certificate. */
export function useAsking(site: Site, canManage: boolean) {
  const primary = site.domains.find((d) => d.primary);
  return useQuery(
    SiteService.method.askSite,
    { siteId: site.id },
    {
      enabled:
        canManage &&
        serverHasSite(site) &&
        !!(primary || site.previewDomain) &&
        !primary?.proof &&
        !primary?.certificateNotAfter,
      retry: false,
      refetchInterval: (query) => {
        const got = query.state.data;
        if (got?.reached) return false;
        // Whoever has to change something elsewhere, needs a while for it.
        const theirs = got && !got.leadsHere && primary && !comesByItself(primary);
        return theirs || query.state.error ? eachMinute : 5_000;
      },
    },
  );
}

/** A site as it is being made, and the lit door at the end (ADR-0081). */
export function BeingMade({
  site,
  canManage,
  onChange,
  children,
}: {
  site: Site;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  /** What else there is, such as its removal. */
  children?: ReactNode;
}) {
  const app = useApp(site);
  const asking = useAsking(site, canManage);
  const isNew = useStillNew(site, canManage);
  const into = useIntoWordPress(site);
  const making = makingOf(
    site,
    asking.data,
    site.appContainer
      ? {
          name: app?.catalog?.name || app?.name || "Its app",
          running: app?.state === ProcessState.READY,
          note: app && describeApp(app),
        }
      : undefined,
  );
  const primary = site.domains.find((d) => d.primary);
  const address = primary?.name || site.previewDomain || undefined;
  const title = primary ? titleFor(primary.name) : titleFor(site.name);
  const files = !site.appContainer && isNew.data === true;
  const placed = serverHasSite(site);
  // Its app is there, and waits for whoever makes the first account in it.
  const closed =
    !!address &&
    site.locked &&
    !site.installation &&
    making.steps.every((s) => s.state === "done" || s.id === "open");
  const wordpress = site.wordpress && canManage && !site.installation;
  const proofs = toShow(site.domains);
  const [head, says] = headOf(site, making, title, address, {
    files: files && placed,
    closed,
    setUp: app?.catalog?.setupText,
  });
  return (
    <div className="mx-auto flex w-full max-w-4xl flex-col gap-5">
      {proofs.map((proof) => (
        <ShowDomain
          key={proof.domain}
          proof={proof}
          projectId={site.projectId}
          what="The site is not there until you show that it is yours"
          canManage={canManage}
          onChange={onChange}
        />
      ))}
      {making.leads && primary && (
        <LeadHere
          site={site}
          domain={primary}
          asked={asking.data}
          at={asking.dataUpdatedAt ? new Date(asking.dataUpdatedAt) : undefined}
          busy={asking.isFetching}
          onLook={() => void asking.refetch()}
        />
      )}
      <section
        aria-label={title}
        className="flex flex-wrap items-center gap-x-12 gap-y-7 rounded-xl border border-line bg-surface p-5 sm:p-10"
      >
        <LitDoor
          light={files ? Math.min(0.5, making.light) : making.light}
          label={
            making.up && !files
              ? "A door, and its light is on"
              : "A door. Its light comes on when the site is there"
          }
          className="mx-auto h-44 sm:h-64"
        />
        <div className="flex min-w-0 flex-[1_1_22rem] flex-col gap-5">
          <div role="status">
            <h1 className="text-2xl font-semibold tracking-tight [overflow-wrap:anywhere] sm:text-3xl">
              {head}
            </h1>
            <p className="mt-1.5 text-fg-muted [overflow-wrap:anywhere]">{says}</p>
          </div>
          {making.failed ? (
            <InstallationProgress site={site} canManage={canManage} onChange={onChange} />
          ) : (
            (!making.up || making.waits) &&
            !(files && placed && !making.waits) && (
              <Steps label={`How far ${title} is`} steps={making.steps} />
            )
          )}
          {files && placed && canManage && (
            <BringFiles
              site={site}
              onDone={async () => {
                await isNew.refetch();
                await onChange();
              }}
            />
          )}
          {!files && placed && site.kind !== SiteKind.APP && !site.wordpress && (
            <WhatCame site={site} />
          )}
          {closed && canManage && (
            <ClosedSiteActions
              site={site}
              label="Open it, and make your account"
              onChange={onChange}
            />
          )}
          {making.up && address && !files && (
            <div className="flex flex-wrap gap-2.5">
              {wordpress ? (
                <Button
                  variant="primary"
                  size="md"
                  busy={into.busy}
                  className="flex-[1_1_12rem] text-base"
                  onClick={() => void into.enter()}
                >
                  Write the first page
                </Button>
              ) : (
                site.kind !== SiteKind.APP && (
                  <Link
                    to={projectPath}
                    params={sectionParams(site.projectId, "files")}
                    className={`${buttonClasses({ variant: "primary", size: "md" })} flex-[1_1_12rem] text-base`}
                  >
                    Open its files
                  </Link>
                )
              )}
              <a
                href={`https://${address}/`}
                target="_blank"
                rel="noreferrer"
                className={`${buttonClasses({ size: "md" })} flex-[1_1_9rem] text-base`}
              >
                Look at it
              </a>
            </div>
          )}
          {making.waits && !site.installation && !files && (
            <div className="flex flex-wrap items-center gap-x-4 gap-y-2.5">
              {wordpress && (
                <Button busy={into.busy} onClick={() => void into.enter()}>
                  Edit in WordPress
                </Button>
              )}
              {site.previewDomain && !site.locked && (
                <p className="text-sm text-fg-muted">
                  Until then, it is at{" "}
                  <a
                    href={`https://${site.previewDomain}/`}
                    target="_blank"
                    rel="noreferrer"
                    className="underline underline-offset-4 [overflow-wrap:anywhere]"
                  >
                    {site.previewDomain}
                  </a>
                </p>
              )}
              {site.previewDomain && site.locked && canManage && (
                <OpenClosedSite site={site} domain={site.previewDomain} label="Open the preview" />
              )}
            </div>
          )}
          {!address && placed && canManage && !site.installation && (
            <div>
              <Link
                to={projectPath}
                params={siteParams(site, "address")}
                className={buttonClasses({ variant: "primary" })}
              >
                Give it an address
              </Link>
            </div>
          )}
          <IntoWordPressNotice into={into} />
          {asking.error && !making.up && placed && (
            <Notice tone="warning">
              Its server could not be asked: {errorMessage(asking.error)}
            </Notice>
          )}
        </div>
      </section>
      {(making.up || closed || making.waits) && !files && (
        <WhatNext site={site} into={into} wordpress={wordpress} />
      )}
      {children}
    </div>
  );
}

/** How far an app in a container is. */
function describeApp(app: ContainerApp): string | undefined {
  if (app.state === ProcessState.READY) return undefined;
  if (app.state === ProcessState.FAILED || app.state === ProcessState.DEGRADED) {
    return app.message.split("\n")[0];
  }
  return "The server downloads it, which can take a few minutes";
}

function headOf(
  site: Site,
  making: Making,
  title: string,
  address: string | undefined,
  is: { files: boolean; closed: boolean; setUp?: string },
): [string, string] {
  if (making.failed) return [`${title} could not be made`, "Your answers are still there."];
  if (is.files) {
    return making.waits
      ? ["Now your files", "And one thing more is left, that only you can do."]
      : ["Now your files", `The place for ${address ?? title} is there.`];
  }
  if (!address && making.up) {
    return [`${title} is there`, "Nobody finds it yet: it has no address."];
  }
  if (making.up) return [`${title} is up`, address ?? ""];
  if (making.waits && !site.installation) {
    return [`${title} is ready`, "One thing is left, and only you can do it."];
  }
  if (is.closed) {
    return [
      `${title} is ready for you`,
      `${is.setUp ? `${is.setUp} ` : ""}Then open it to everyone. Until you do, visitors read that it is being set up.`,
    ];
  }
  return [`${title} is being made`, "You need not wait here. It goes on without you."];
}

/** What people do next with a site that is new. */
function WhatNext({
  site,
  into,
  wordpress,
}: {
  site: Site;
  into: ReturnType<typeof useIntoWordPress>;
  wordpress: boolean;
}) {
  const text = (title: string, says: string) => (
    <span className="flex flex-col py-1.5 text-start">
      <span className="font-semibold">{title}</span>
      <span className="font-normal text-fg-muted">{says}</span>
    </span>
  );
  return (
    <section aria-label="What people do next" className="flex flex-col gap-3">
      <h2 className="text-lg font-semibold">What people do next</h2>
      <ul className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,16rem),1fr))] gap-3">
        <li className="flex">
          {wordpress ? (
            <button
              type="button"
              disabled={into.busy}
              onClick={() => void into.enter()}
              className={`${tileClasses} flex-1`}
            >
              <PenLine aria-hidden size={20} />
              {text("Choose how it looks", "Thousands of designs, in WordPress")}
            </button>
          ) : (
            <Link
              to={projectPath}
              params={sectionParams(site.projectId, "files")}
              className={`${tileClasses} flex-1`}
            >
              <FolderOpen aria-hidden size={20} />
              {text("Open its files", "Change them here, or with a program")}
            </Link>
          )}
        </li>
        <li className="flex">
          <Link
            to={projectPath}
            params={sectionParams(site.projectId, "files")}
            className={`${tileClasses} flex-1`}
          >
            <UserPlus aria-hidden size={20} />
            {text("Let somebody help", "For this one alone, if you like")}
          </Link>
        </li>
        <li className="flex">
          <Link to={projectPath} params={siteParams(site)} className={`${tileClasses} flex-1`}>
            <LayoutGrid aria-hidden size={20} />
            {text("All about it", "Its visitors, its settings, and how to remove it")}
          </Link>
        </li>
      </ul>
    </section>
  );
}
