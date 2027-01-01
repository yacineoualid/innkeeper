// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type BackupProblem,
  BackupService,
  type GetCurrentUserResponse,
  SetupService,
} from "@innkeeper/api";
import { Badge, Button, Card, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { describeProblem } from "../../lib/backups.ts";
import { errorMessage } from "../../lib/errors.ts";
import { sectionParams } from "../../lib/projects.ts";
import { can, Permission } from "../../lib/session.ts";
import { kitAdvice } from "./OwnBackup.tsx";

/** How many problems are shown until more are asked for. */
const few = 5;

/** Whether the projects' backups are well, for the console's first page (ADR-0028). */
export function BackupHealth({ me }: { me: GetCurrentUserResponse | undefined }) {
  const { data, error, isPending } = useQuery(
    BackupService.method.listBackupProblems,
    {},
    { refetchInterval: 60_000 },
  );
  return (
    <Card title="Backups">
      <div className="flex flex-col gap-3 text-sm">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && !data.hasPlace && (
          <Notice tone="warning">
            Nothing is backed up: there is no place for backups yet. Choose one in <ToSettings />.
          </Notice>
        )}
        {data?.hasPlace && data.problems.length === 0 && <p>{allWell(data.projects)}</p>}
        {data && data.problems.length > 0 && <Problems problems={data.problems} />}
        {data?.hasPlace && can(me, Permission.SettingsRead) && (
          <>
            <KitAdvice />
            <EmailAdvice />
          </>
        )}
      </div>
    </Card>
  );
}

function allWell(projects: number): string {
  if (projects === 0) return "No project is backed up every night yet.";
  return projects === 1
    ? "One project is backed up every night, and nothing is wrong."
    : `${projects} projects are backed up every night, and nothing is wrong.`;
}

function ToSettings() {
  return (
    <Link to="/console/settings" hash="backups" className="underline underline-offset-4">
      Settings
    </Link>
  );
}

function Problems({ problems }: { problems: BackupProblem[] }) {
  const [all, setAll] = useState(false);
  return (
    <>
      <ul aria-label="Problems with backups" className="flex flex-col gap-3">
        {(all ? problems : problems.slice(0, few)).map((p) => {
          const d = describeProblem(p);
          return (
            <li key={`${p.accountId} ${p.kind}`} className="flex flex-col gap-1">
              <div className="flex flex-wrap items-center gap-2">
                {p.accountId ? (
                  <Link
                    to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
                    params={sectionParams(p.accountId, "backups")}
                    className="font-medium underline-offset-4 hover:underline"
                  >
                    {p.project}
                  </Link>
                ) : (
                  <Link
                    to="/console/settings"
                    hash="backups"
                    className="font-medium underline-offset-4 hover:underline"
                  >
                    {p.project}
                  </Link>
                )}
                <Badge tone={d.tone}>{d.label}</Badge>
              </div>
              <p className="break-words text-fg-muted">{d.text}</p>
            </li>
          );
        })}
      </ul>
      {!all && problems.length > few && (
        <div>
          <Button size="sm" onClick={() => setAll(true)}>
            Show all {problems.length}
          </Button>
        </div>
      )}
    </>
  );
}

/** Whether anybody could open the backups without this server. */
function KitAdvice() {
  const own = useQuery(BackupService.method.getOwnBackup).data;
  const advice = own && kitAdvice(own);
  if (!advice) return null;
  return (
    <Notice tone="warning">
      {advice} An owner finds it in <ToSettings />.
    </Notice>
  );
}

/** Whether anybody is written to about them. */
function EmailAdvice() {
  const setup = useQuery(SetupService.method.getSetup).data?.setup;
  if (!setup) return null;
  if (!setup.answers?.email?.host) {
    return (
      <Notice tone="warning">
        Nobody is written to when a backup fails: there is no email relay. Add one in <ToSettings />
        .
      </Notice>
    );
  }
  if (!setup.emailStatus?.problem) return null;
  return (
    <Notice tone="danger">
      The last email could not be sent. {setup.emailStatus.problem} Look at the relay in{" "}
      <ToSettings />.
    </Notice>
  );
}
