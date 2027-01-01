// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  AlertKind,
  BackupService,
  BesideService,
  type BesideTrouble,
  DeskService,
  MonitorService,
  type Site,
  SiteKind,
  SiteService,
  type Ticket,
} from "@innkeeper/api";
import { Button, buttonClasses, Notice, textLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { CircleCheck, TriangleAlert } from "lucide-react";
import { useEffect, useEffectEvent, useRef } from "react";
import { describeRestoreState, restoring } from "../../lib/backups.ts";
import { tellChange } from "../../lib/changes.ts";
import { errorMessage } from "../../lib/errors.ts";
import {
  addressOf,
  atWhen,
  clockTime,
  sinceWhen,
  thatNight,
  whichNight,
} from "../../lib/glance.ts";
import { projectPath, sectionParams, siteParams } from "../../lib/projects.ts";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";
import { GoBack } from "../panel/first/GoBack.tsx";
import { useTrouble } from "../panel/first/useTrouble.ts";
import { useBeside } from "./Beside.tsx";

/** What was put back longer ago than that has nothing to do with the question. */
const lately = 2 * 3_600_000;

/**
 * What Innkeeper knows is wrong with what whoever asks has, above the answer, with what puts it right (ADR-0083). Their
 * servers are asked for jobs that failed.
 */
export function Found({
  ticket: t,
  canAnswer,
  onChange,
}: {
  ticket: Ticket;
  canAnswer: boolean;
  onChange: () => Promise<unknown>;
}) {
  const { data, refetch } = useBeside(t.id);
  const has = (data?.projects.length ?? 0) > 0;
  const { data: jobs, error } = useQuery(
    BesideService.method.readBesideJobs,
    { ticketId: t.id },
    { refetchInterval: 300_000, enabled: has },
  );
  if (!data || !has) return null;
  const all = [...data.troubles, ...(jobs?.troubles ?? [])];
  const now = all.filter((x) => !x.endedAt);
  const over = all.filter((x) => x.endedAt);
  // The ticket's own project first. What is wrong with the sites of the others is on the pages of these.
  const projects = [...new Set([t.projectId, ...now.map((x) => x.projectId)])].filter(Boolean);
  const said = { ticketId: t.id, canAnswer, onChange };
  return (
    <div className="flex flex-col gap-3 text-sm">
      {now.length > 0 && (
        <section
          aria-label="Innkeeper found this"
          className="flex gap-3 rounded-xl bg-danger-soft px-4 py-3.5"
        >
          <TriangleAlert aria-hidden size={21} className="mt-0.5 shrink-0 text-danger-fg" />
          <div className="flex min-w-0 flex-1 flex-col gap-2.5">
            <h3 className="font-semibold">Innkeeper found this</h3>
            <ul className="flex flex-col gap-1.5">
              {now.map((x) => (
                <li key={keyOf(x)} className="[overflow-wrap:anywhere]">
                  {x.project ? `${x.project}: ${x.text}` : x.text}
                  {x.beganAt && (
                    <span className="text-fg-muted">
                      {" "}
                      Since {sinceWhen(timestampDate(x.beganAt))}.
                    </span>
                  )}
                </li>
              ))}
            </ul>
            {projects.slice(0, 3).map((id) => (
              <BrokenSites key={id} projectId={id} {...said} />
            ))}
          </div>
        </section>
      )}
      {projects.slice(0, 1).map((id) => (
        <PutBack
          key={id}
          projectId={id}
          still={now.some((x) => x.projectId === id)}
          onDone={() => {
            void refetch();
            tellChange();
          }}
        />
      ))}
      {over.length > 0 && (
        <section aria-label="What went wrong in the last day" className="text-fg-muted">
          <h3 className="font-medium">What went wrong in the last day, and is over</h3>
          <ul className="mt-1 flex flex-col gap-1">
            {over.map((x) => (
              <li key={keyOf(x)} className="[overflow-wrap:anywhere]">
                {x.project ? `${x.project}: ${x.text}` : x.text} It ended{" "}
                {x.endedAt && atWhen(timestampDate(x.endedAt))}.
              </li>
            ))}
          </ul>
        </section>
      )}
      {all.length === 0 && jobs && jobs.unknown.length === 0 && (
        <p className="text-fg-muted">Nothing has failed in their projects in the last day.</p>
      )}
      {jobs && jobs.unknown.length > 0 && (
        <p className="[overflow-wrap:anywhere] text-warning-fg">
          The server of {jobs.unknown.join(", ")} does not answer, so nobody knows whether scheduled
          jobs failed there.
        </p>
      )}
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
    </div>
  );
}

const keyOf = (x: BesideTrouble) => `${x.projectId} ${x.text} ${x.beganAt?.seconds}`;

interface Saying {
  ticketId: string;
  canAnswer: boolean;
  onChange: () => Promise<unknown>;
}

/** The sites of a project that do not work, each with the way back to before that. */
function BrokenSites({ projectId, ...said }: { projectId: string } & Saying) {
  const alerts = useQuery(
    MonitorService.method.listAlerts,
    { accountId: projectId },
    { retry: false, refetchInterval: 60_000 },
  ).data?.alerts.filter((a) => a.kind === AlertKind.SITE && !a.endedAt);
  const sites = useQuery(
    SiteService.method.listSites,
    { projectId },
    { retry: false, enabled: (alerts?.length ?? 0) > 0 },
  ).data?.sites;
  const down = sites?.filter((s) => alerts?.some((a) => a.siteId === s.id)) ?? [];
  return down.map((s) => <BrokenSite key={s.id} site={s} {...said} />);
}

function BrokenSite({ site, ticketId, canAnswer, onChange }: { site: Site } & Saying) {
  const { can } = useSide();
  const desk = createClient(DeskService, useTransport());
  const { shortly, good, backups } = useTrouble(site);
  const name = addressOf(site) || site.name;
  const back = good && site.kind !== SiteKind.APP && can(Permission.HostingManage);
  return (
    <div className="flex flex-col gap-2.5">
      {shortly.length > 0 && (
        <p className="[overflow-wrap:anywhere]">
          Shortly before:{" "}
          {shortly
            .map((h) => `${h.at && clockTime(timestampDate(h.at))} ${h.name} ${h.brief}`.trim())
            .join("; ")}
          .
        </p>
      )}
      <div className="flex flex-wrap gap-2">
        {back && (
          <GoBack
            site={site}
            backups={backups}
            first={good}
            ask="Ask them first, if somebody may have ordered or written something since. They read under “What happened lately” that you did it."
            onBegun={async (to) => {
              // The others who answer read it in the ticket. Nothing is written to the customer by itself.
              if (canAnswer) {
                await desk
                  .noteTicket({
                    id: ticketId,
                    text: `I put ${name} back to how it was ${whichNight(to)}.`,
                  })
                  // It has begun all the same, and the ticket says so below.
                  .catch(() => undefined);
              }
              await onChange();
            }}
          >
            <Button>
              {/^last night$/.test(thatNight(good))
                ? "Put last night’s version back…"
                : `Put the version of ${thatNight(good)} back…`}
            </Button>
          </GoBack>
        )}
        <Link to={projectPath} params={siteParams(site)} className={buttonClasses()}>
          Look at {name}
        </Link>
      </div>
    </div>
  );
}

/** What was put back a short while ago, from here or elsewhere, and how far that is. */
function PutBack({
  projectId,
  still,
  onDone,
}: {
  projectId: string;
  /** Something is wrong there all the same, as far as is known. */
  still: boolean;
  onDone: () => void;
}) {
  const { data } = useQuery(
    BackupService.method.listBackups,
    { accountId: projectId },
    {
      retry: false,
      refetchInterval: (q) => (q.state.data?.restores.some(restoring) ? 5_000 : 60_000),
    },
  );
  const last = data?.restores
    .filter(
      (r) => r.inPlace && r.createdAt && Date.now() - timestampDate(r.createdAt).getTime() < lately,
    )
    .toSorted((a, b) => Number((b.createdAt?.seconds ?? 0n) - (a.createdAt?.seconds ?? 0n)))[0];
  const goesOn = !!last && restoring(last);
  const was = useRef(goesOn);
  const done = useEffectEvent(onDone);
  useEffect(() => {
    if (was.current && !goesOn) done();
    was.current = goesOn;
  }, [goesOn]);
  if (!last) return null;
  const good = !goesOn && !last.problem;
  return (
    <section
      aria-label="What was put back"
      className={`flex gap-3 rounded-xl px-4 py-3.5 ${good && !still ? "bg-success-soft" : "bg-track"}`}
    >
      <CircleCheck
        aria-hidden
        size={21}
        className={`mt-0.5 shrink-0 ${good && !still ? "text-success-fg" : "text-fg-muted"}`}
      />
      <div className="flex min-w-0 flex-col gap-1">
        <h3 className="font-semibold">
          {goesOn
            ? `It is being put back: ${describeRestoreState(last.state).label.toLowerCase()}`
            : !good
              ? "Not all could be put back"
              : still
                ? "It is put back"
                : "It is put back, and nothing is wrong any more"}
        </h3>
        <p className="[overflow-wrap:anywhere]">
          {last.backupAt && `To how it was ${whichNight({ startedAt: last.backupAt })}. `}
          {good && still && "Innkeeper looks within a few minutes whether it works. "}
          {last.problem && `${last.problem} `}
          <Link to={projectPath} params={sectionParams(projectId, "backups")} className={textLink}>
            Their backups
          </Link>
        </p>
      </div>
    </section>
  );
}
