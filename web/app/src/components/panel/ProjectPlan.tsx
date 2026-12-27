// SPDX-License-Identifier: AGPL-3.0-only

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import {
  type Account,
  LimitKind,
  PlanService,
  type ProjectLimit,
  type SentTraffic,
} from "@innkeeper/api";
import { Card, Meter, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { formatSize, measuredEvery, moment } from "../../lib/monitor.ts";
import { describeLimit, describeReached, limitInfo, limitName } from "../../lib/plans.ts";
import { extrasText } from "../../lib/sales.ts";
import { can, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";

/**
 * A project's plan: what it has of each limit, what it reached lately, and
 * what it sent this month (ADR-0035, decisions 16 and 19).
 */
export function ProjectPlan({ project }: { project: Account }) {
  const me = useCurrentUser().data;
  const { data, error, isPending } = useQuery(
    PlanService.method.readProjectLimits,
    { projectId: project.id },
    { refetchInterval: measuredEvery },
  );
  const limits = data?.limits;
  const limited = limits?.limits.filter((l) => l.most !== undefined && limitInfo(l.kind)) ?? [];
  const counted = limited.filter((l) => l.used !== undefined && l.most !== 0n);
  // What nobody counts, or may not be there at all, in a few words.
  const others = limited.filter((l) => !counted.includes(l));
  const extras = limits?.limits.filter((l) => l.extra > 0n) ?? [];
  const less = limits?.limits.filter((l) => l.less) ?? [];
  const reached = describeReached(limits?.reached);
  return (
    <Card
      title={limits?.planName ? `Plan: ${limits.planName}` : "Limits"}
      description={limits?.planDescription || undefined}
      actions={
        can(me, Permission.ProjectsManage) && (
          <Link to="/console/accounts" className="text-sm underline underline-offset-4">
            Change
          </Link>
        )
      }
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {limits && (
        <div className="flex flex-col gap-5">
          <div className="grid gap-x-8 gap-y-4 sm:grid-cols-2 lg:grid-cols-3">
            {counted.map((l) => (
              <LimitMeter key={l.kind} limit={l} />
            ))}
          </div>
          {others.length > 0 && (
            <dl className="grid gap-x-8 gap-y-2 text-sm sm:grid-cols-2 lg:grid-cols-3">
              {others.map((l) => {
                const info = limitInfo(l.kind);
                return (
                  <div key={l.kind} className="flex items-baseline justify-between gap-3">
                    <dt className="text-fg-muted">{info && limitName(info)}</dt>
                    <dd>
                      {describeLimit(l)}
                      {!!l.used && ` more than the ${l.used} that it has`}
                    </dd>
                  </div>
                );
              })}
            </dl>
          )}
          {limits.newUntil && <AtFirst until={limits.newUntil} less={less} />}
          {extras.length > 0 && (
            <p className="text-sm">
              Extras are in it: {extrasText(extras.map((l) => ({ ...l, most: l.extra })))}.
            </p>
          )}
          <section aria-label="Reached in the last seven days" className="flex flex-col gap-2">
            <h3 className="text-sm font-medium">Reached in the last seven days</h3>
            {reached.length === 0 ? (
              <p className="text-sm text-fg-muted">None of them held the project back.</p>
            ) : (
              <ul className="list-disc ps-5 text-sm">
                {reached.map((r) => (
                  <li key={r}>{r}</li>
                ))}
              </ul>
            )}
            {reached.length > 0 && !isStaff(me) && (
              <p className="text-sm text-fg-muted">
                If it needs more, ask your host for a larger plan.
              </p>
            )}
          </section>
          <Month month={limits.month} />
        </div>
      )}
    </Card>
  );
}

/** What is less for the project of a new customer, and until when (ADR-0052). */
function AtFirst({ until, less }: { until: Timestamp; less: ProjectLimit[] }) {
  const later = less.map((l) => {
    const info = limitInfo(l.kind);
    return info && `${limitName(info)}: ${describeLimit({ kind: l.kind, most: l.later })}`;
  });
  return (
    <Notice tone="info">
      Until {formatDate(until)}, this project’s mailboxes and programs can write to 100 recipients
      an hour together, and its programs send mail through this server’s mail server only. It is so
      for every new customer, as those who send spam come and go quickly.
      {later.length > 0 && <> Afterwards: {later.filter(Boolean).join("; ")}.</>}
    </Notice>
  );
}

/** Of processes and CPU, much is normal; what is counted is full when it is. */
const measured = [LimitKind.CPU, LimitKind.MEMORY, LimitKind.PROCESSES];

function LimitMeter({ limit }: { limit: ProjectLimit }) {
  const info = limitInfo(limit.kind);
  if (!info) return null;
  const isCount = !measured.includes(limit.kind) && limit.kind !== LimitKind.DISK_SPACE;
  return (
    <Meter
      label={limitName(info)}
      value={Number(limit.used)}
      max={Number(limit.most) || undefined}
      format={(n) => info.text(BigInt(Math.round(n)))}
      // All five of five sites is no cause for alarm.
      warnAt={isCount ? 1.01 : undefined}
      dangerAt={isCount ? 1.01 : undefined}
    />
  );
}

function Month({ month }: { month: SentTraffic | undefined }) {
  if (!month) return null;
  const since = new Date(moment(month.since)).toLocaleDateString("en", {
    month: "long",
    timeZone: "UTC",
  });
  return (
    <section aria-label={`Sent in ${since}`} className="flex flex-col gap-2">
      <h3 className="text-sm font-medium">Sent in {since}</h3>
      <p className="text-sm">
        {formatSize(Number(month.sitesBytes))} to the visitors of its sites, and{" "}
        {formatSize(Number(month.programsBytes))} by its own programs to other servers. There is no
        limit on that.
      </p>
    </section>
  );
}
