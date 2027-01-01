// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Backup,
  BackupProblemKind,
  BackupService,
  BackupState,
  SiteService,
} from "@innkeeper/api";
import { Button, Card, Columns, Days, EmptyState, Notice, PageHead } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { History } from "lucide-react";
import { type ReactNode, useState } from "react";
import { describeProblem, goesOn, restoring, usable } from "../../lib/backups.ts";
import { backupDay, backupDays, takenAt } from "../../lib/copies.ts";
import { errorMessage } from "../../lib/errors.ts";
import { clockTime, whichNight } from "../../lib/glance.ts";
import { useItem } from "../../lib/items.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import { Opens } from "../Opens.tsx";
import { BackupContents, type BackupPart, backupParts } from "./BackupContents.tsx";
import { Copies, Restores } from "./backups/Copies.tsx";
import { Kept } from "./backups/Kept.tsx";
import { Since } from "./backups/Since.tsx";
import { ThatDay } from "./backups/ThatDay.tsx";
import { SectionLink } from "./ProjectNav.tsx";
import { TakeAlong } from "./TakeAlong.tsx";

/** For how long what was put back stands at the top. */
const news = 24 * 60 * 60 * 1000;

const titles: Record<BackupPart, string> = {
  files: "A file or a folder",
  mail: "Mail",
  databases: "A database",
  apps: "Data of an app",
};

/**
 * A project's backups (ADR-0028, ADR-0082). They begin with a day: what one can have back of it, and beside that what
 * happened since. item is a backup that somebody looks into, and part what of it.
 */
export function Backups({
  projectId,
  canManage,
  canTake = canManage,
  item,
  part,
}: {
  projectId: string;
  canManage: boolean;
  /** Whether they may download what is in backups, also if they can change nothing. */
  canTake?: boolean;
  item?: string;
  part?: string;
}) {
  const transport = useTransport();
  const staff = isStaff(useCurrentUser().data);
  const { data, error, isPending, refetch } = useQuery(
    BackupService.method.listBackups,
    { accountId: projectId },
    {
      refetchInterval: (query) =>
        query.state.data?.backups.some(goesOn) || query.state.data?.restores.some(restoring)
          ? 2_000
          : 60_000,
    },
  );
  const sites = useQuery(SiteService.method.listSites, { projectId }, { retry: false });
  const [busy, setBusy] = useState<"start" | "nightly">();
  const [failure, setFailure] = useState<string>();
  const [chosen, setChosen] = useState<string>();
  const [all, setAll] = useState<boolean>();
  const open = useItem(projectId, "backups");

  async function act(what: "start" | "nightly", call: () => Promise<unknown>) {
    setBusy(what);
    setFailure(undefined);
    try {
      await call();
      await refetch();
    } catch (e) {
      setFailure(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  const client = createClient(BackupService, transport);
  const place = data?.place;
  const backups = data?.backups ?? [];
  const restores = data?.restores ?? [];
  const good = backups.filter(usable);
  const into = item ? backups.find((b) => b.id === item) : undefined;
  if (into && canTake && usable(into)) {
    const only = backupParts.find((p) => p === part);
    return (
      <>
        <PageHead
          title={only ? titles[only] : "All that is in it"}
          back={
            <SectionLink projectId={projectId} section="backups">
              Backups
            </SectionLink>
          }
        >
          As of {backupDay(into)}, {clockTime(takenAt(into))}.{" "}
          {canManage
            ? "Choose what to put back, or download it. Nothing changes before you start it below."
            : "Download what you need."}
        </PageHead>
        <div className="rounded-xl border border-line bg-surface p-5 sm:p-6">
          <BackupContents
            key={`${into.id} ${only}`}
            backup={into}
            only={only}
            canManage={canManage}
            onStarted={() => {
              open();
              void refetch();
            }}
          />
        </div>
      </>
    );
  }

  // How the first one goes stands there at once, and stays.
  const watch = backups.length > 0 && good.length === 0;
  if (watch && all === undefined) setAll(true);
  const [last] = good;
  const that = good.find((b) => b.id === chosen) ?? last;
  const running = backups.some(goesOn);
  const lately = restores.some(
    (r) => restoring(r) || (r.createdAt && Date.now() - takenAt(r).getTime() < news),
  );
  const [newest] = backups;
  return (
    <>
      <PageHead
        title="Backups"
        actions={
          place &&
          canManage && (
            <Button
              size="md"
              busy={busy === "start"}
              disabled={busy !== undefined || running}
              onClick={() => void act("start", () => client.startBackup({ accountId: projectId }))}
            >
              Back up now
            </Button>
          )
        }
      >
        {data && place && head(data.nightly, last, running)}
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && !place && (
        <Notice tone="warning">
          This project is not backed up: there is no place for backups yet.{" "}
          {staff ? (
            <>
              Choose one in{" "}
              <Link to="/console/settings" hash="backups" className="underline underline-offset-4">
                Settings
              </Link>
              .
            </>
          ) : (
            "Your host chooses one."
          )}
        </Notice>
      )}
      {data?.problems
        .filter((p) => p.kind === BackupProblemKind.MISSING || p.kind === BackupProblemKind.GONE)
        .map((p) => (
          <Notice key={p.kind} tone="danger">
            {describeProblem(p).text}
          </Notice>
        ))}
      {newest?.state === BackupState.FAILED && (
        <Notice tone="warning" title={`The backup of ${whichNight(newest)} failed`}>
          {newest.problem}
        </Notice>
      )}
      {data?.damage && (
        <Notice tone="danger">
          The backups may be damaged. {data.damage} A new backup stores again what is missing.
        </Notice>
      )}
      {failure && <Notice tone="danger">{failure}</Notice>}
      {item && data && !into && (
        <Notice tone="warning">There is no such backup any more. Choose another day.</Notice>
      )}
      {lately && <Restores restores={restores} />}
      {data && place && good.length === 0 && (
        <EmptyState icon={<History size={28} />} title="There are no backups yet">
          {data.nightly ? "The first one comes by itself, this night." : "Make the first one now."}
        </EmptyState>
      )}
      {that && (
        <Card title="As it was on…">
          <Days
            legend="Which day"
            name="backup-day"
            days={backupDays(backups)}
            value={that.id}
            onChange={setChosen}
          />
        </Card>
      )}
      {data && (
        <Columns
          beside={
            <>
              {that && <Since key={that.id} projectId={projectId} backup={that} />}
              <Kept
                data={data}
                staff={staff}
                busy={busy !== undefined}
                onNightly={
                  canManage
                    ? (nightly) =>
                        void act("nightly", () =>
                          client.setNightlyBackups({ accountId: projectId, nightly }),
                        )
                    : undefined
                }
              />
              {canTake && place && <TakeAlong backups={backups} canManage={canManage} />}
            </>
          }
        >
          {that && (
            <ThatDay
              projectId={projectId}
              backup={that}
              backups={backups}
              sites={sites.data?.sites ?? []}
              canManage={canManage}
              canTake={canTake}
            />
          )}
          {!lately && restores.length > 0 && <Restores restores={restores} />}
          {backups.length > 0 && (
            <Quiet>
              <Opens
                title="All backups, and how each went"
                says={all ? undefined : howMany(backups)}
                open={!!all}
                onToggle={() => setAll(!all)}
              >
                <Copies
                  backups={backups}
                  here={place?.name}
                  opens={(b) => canTake && usable(b)}
                  onOpen={(b) => open(b.id)}
                />
              </Opens>
            </Quiet>
          )}
        </Columns>
      )}
    </>
  );
}

/** A frame like that of a card, for something that is closed most of the time. */
const Quiet = ({ children }: { children: ReactNode }) => (
  <div className="rounded-xl border border-line bg-surface px-6 py-2 text-sm">{children}</div>
);

function howMany(backups: Backup[]): string {
  const bad = backups.filter((b) => !usable(b) && !goesOn(b)).length;
  const all = backups.length === 1 ? "One" : `${backups.length} of them`;
  return bad === 0 ? `${all}, and nothing went wrong` : `${all}, ${bad} of which cannot be used`;
}

function head(nightly: boolean, last: Backup | undefined, running: boolean): string {
  return [
    nightly ? "One each night." : "",
    last ? `The last one is from ${whichNight(last)}.` : "",
    running ? "Another one is being made now." : "",
  ]
    .filter(Boolean)
    .join(" ");
}
