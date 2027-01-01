// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { BackupService, BackupState, type GetOwnBackupResponse } from "@innkeeper/api";
import { Button, Notice, Rule } from "@innkeeper/ui";
import { useState } from "react";
import { goesOn } from "../../lib/backups.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { saveText } from "../../lib/saveFile.ts";
import { settingNames } from "../../lib/settings.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

const useOwn = () =>
  useQuery(
    BackupService.method.getOwnBackup,
    {},
    { refetchInterval: (query) => (query.state.data?.backups.some(goesOn) ? 2_000 : 60_000) },
  );

/** How Innkeeper itself is backed up (ADR-0028, decision 11). */
export function OwnBackup({ canManage }: { canManage: boolean }) {
  const transport = useTransport();
  const { data, error, refetch } = useOwn();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const last = data?.backups[0];

  async function start() {
    setBusy(true);
    setFailure(undefined);
    try {
      await createClient(BackupService, transport).startOwnBackup({});
      await refetch();
    } catch (e) {
      setFailure(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const trouble = [
    error && errorMessage(error),
    data?.damage &&
      `The backups may be damaged. ${data.damage} A new backup stores again what is missing.`,
    last?.problem,
    failure,
  ].filter((t): t is string => !!t);
  return (
    <Rule
      name={settingNames.own[0]}
      holds={data ? howOwnIs(data) : "…"}
      action={
        canManage &&
        data?.place && (
          <Button
            busy={busy}
            disabled={busy || data.backups.some(goesOn)}
            onClick={() => void start()}
          >
            Back it up now
          </Button>
        )
      }
      below={
        trouble.length > 0 && (
          <div className="flex flex-col gap-3">
            {trouble.map((text) => (
              <Notice key={text} tone="danger">
                {text}
              </Notice>
            ))}
          </div>
        )
      }
    >
      {data &&
        (data.place
          ? [
              "Its database, its keys and its settings, every night, to the same place as the projects. With them, a lost server can be rebuilt.",
              data.storedBytes > 0n && `They take ${formatBytes(data.storedBytes)} there.`,
              data.nextAt && `The next one is due ${formatTime(data.nextAt)}.`,
            ]
              .filter(Boolean)
              .join(" ")
          : "It is as soon as there is a place: its database, its keys and its settings, every night.")}
    </Rule>
  );
}

function howOwnIs(own: GetOwnBackupResponse): string {
  const last = own.backups[0];
  if (!own.place) return "Not backed up";
  if (!last) return "Is backed up tonight for the first time";
  if (goesOn(last))
    return last.state === BackupState.RUNNING
      ? "Is being backed up now"
      : "Is backed up in a moment";
  const when = formatTime(last.endedAt ?? last.startedAt ?? last.createdAt);
  if (last.state === BackupState.INCOMPLETE) return `Backed up ${when}, but not all of it`;
  return last.state === BackupState.SUCCEEDED
    ? `Backed up ${when}`
    : `The last backup failed ${when}`;
}

/** The recovery kit: who has it, and a button that gives it to an owner. */
export function RecoveryKit({ canTakeKit }: { canTakeKit: boolean }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const { data: own, refetch } = useOwn();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const [taken, setTaken] = useState(false);
  if (!own?.place) return null;

  async function take() {
    setBusy(true);
    setFailure(undefined);
    try {
      const kit = await stepUp(() => createClient(BackupService, transport).getRecoveryKit({}));
      saveText(kit.fileName, kit.content);
      setTaken(true);
      await refetch();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setFailure(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const advice = kitAdvice(own);
  return (
    <Rule
      name={settingNames.kit[0]}
      holds={
        !own.kitTakenAt
          ? "Nobody has the recovery kit yet"
          : own.kitOutdated
            ? "The recovery kit names a place of before"
            : `${own.kitTakenBy || "Somebody on the server's command line"} has the recovery kit since ${formatDate(own.kitTakenAt)}`
      }
      action={
        canTakeKit && (
          <Button
            variant={advice ? "primary" : "secondary"}
            busy={busy}
            onClick={() => void take()}
          >
            {advice ? "Download the recovery kit" : "Get it again"}
          </Button>
        )
      }
      below={
        (failure || taken || advice) && (
          <div className="flex flex-col gap-3">
            {advice && !taken && <Notice tone="warning">{advice}</Notice>}
            {taken && (
              <Notice tone="info">
                Keep it away from this server, such as in a password manager, or on paper in a safe
                place. Whoever has it and can reach the backups can read everything.
              </Notice>
            )}
            {failure && <Notice tone="danger">{failure}</Notice>}
          </div>
        )
      }
    >
      A text file with the recovery key, and where the backups are. If this server is lost, the
      backups can be opened with it, and with nothing else.
      {!canTakeKit && " Only an owner can download it."}
    </Rule>
  );
}

/** What is wrong with who has the recovery kit, as a sentence; empty if nothing is. */
export function kitAdvice(own: GetOwnBackupResponse): string {
  if (!own.place) return "";
  if (!own.kitTakenAt) {
    return "Nobody has the recovery kit yet. Without it, nobody can open the backups once this server is lost.";
  }
  if (own.kitOutdated) {
    return "Backups go to another place now than the last recovery kit says. Download a new one. The key in it is the same.";
  }
  return "";
}
