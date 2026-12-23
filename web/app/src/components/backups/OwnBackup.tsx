// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { BackupService, type GetOwnBackupResponse } from "@innkeeper/api";
import { Badge, Button, Card, Notice, PrimaryButton } from "@innkeeper/ui";
import { useState } from "react";
import { describeBackupState, goesOn } from "../../lib/backups.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/**
 * How Innkeeper itself is backed up, and the recovery kit, for Settings
 * (ADR-0028, decision 11).
 */
export function OwnBackup({ canManage, canTakeKit }: { canManage: boolean; canTakeKit: boolean }) {
  const transport = useTransport();
  const { data, error, isPending, refetch } = useQuery(
    BackupService.method.getOwnBackup,
    {},
    { refetchInterval: (query) => (query.state.data?.backups.some(goesOn) ? 2_000 : 60_000) },
  );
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

  return (
    <Card title="Innkeeper itself">
      <div className="flex flex-col gap-4 text-sm">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && !data.place && (
          <p>
            Innkeeper is not backed up yet. It is as soon as there is a place for backups: its
            database, its keys and its settings, every night.
          </p>
        )}
        {data?.place && (
          <>
            <p>
              Innkeeper's database, its keys and its settings are backed up every night, encrypted,
              to the same place as the projects. With them, a lost server can be rebuilt.
              {data.storedBytes > 0n && ` They take ${formatBytes(data.storedBytes)} there.`}
            </p>
            {last && (
              <div className="flex flex-col gap-1">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge tone={describeBackupState(last.state).tone}>
                    {describeBackupState(last.state).label}
                  </Badge>
                  <span>{formatTime(last.endedAt ?? last.startedAt ?? last.createdAt)}</span>
                </div>
                {last.problem && <p className="break-words text-fg-muted">{last.problem}</p>}
              </div>
            )}
            {data.damage && (
              <Notice tone="danger">
                The backups may be damaged. {data.damage} A new backup stores again what is missing.
              </Notice>
            )}
            {failure && <Notice tone="danger">{failure}</Notice>}
            <div className="flex flex-wrap items-center gap-3">
              {canManage && (
                <Button
                  busy={busy}
                  disabled={busy || data.backups.some(goesOn)}
                  onClick={() => void start()}
                >
                  Back Innkeeper up now
                </Button>
              )}
              {data.nextAt && (
                <span className="text-fg-muted">
                  The next one is due {formatTime(data.nextAt)}.
                </span>
              )}
            </div>
            <RecoveryKit own={data} canTakeKit={canTakeKit} onTaken={() => void refetch()} />
          </>
        )}
      </div>
    </Card>
  );
}

function RecoveryKit({
  own,
  canTakeKit,
  onTaken,
}: {
  own: GetOwnBackupResponse;
  canTakeKit: boolean;
  onTaken: () => void;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const [taken, setTaken] = useState(false);

  async function take() {
    setBusy(true);
    setFailure(undefined);
    try {
      const kit = await stepUp(() => createClient(BackupService, transport).getRecoveryKit({}));
      saveText(kit.fileName, kit.content);
      setTaken(true);
      onTaken();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setFailure(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const advice = kitAdvice(own);
  return (
    <section
      aria-label="Recovery kit"
      className="flex flex-col gap-3 rounded-md border border-line p-3"
    >
      <h3 className="font-medium">Recovery kit</h3>
      <p>
        A text file with the recovery key, and where the backups are. If this server is lost, the
        backups can be opened with it, and with nothing else.
      </p>
      {advice && !taken && <Notice tone="warning">{advice}</Notice>}
      {!advice && own.kitTakenAt && (
        <p className="text-fg-muted">
          {own.kitTakenBy || "Somebody on the server's command line"} last took it{" "}
          {formatTime(own.kitTakenAt)}.
        </p>
      )}
      {taken && (
        <Notice tone="info">
          Keep it away from this server, such as in a password manager, or on paper in a safe place.
          Whoever has it and can reach the backups can read everything.
        </Notice>
      )}
      {failure && <Notice tone="danger">{failure}</Notice>}
      {canTakeKit ? (
        <div>
          <PrimaryButton type="button" busy={busy} onClick={() => void take()}>
            Download the recovery kit
          </PrimaryButton>
        </div>
      ) : (
        <p className="text-fg-muted">Only an owner can download it.</p>
      )}
    </section>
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

/** Saves text as a file of the browser's. */
function saveText(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: "text/plain;charset=utf-8" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}
