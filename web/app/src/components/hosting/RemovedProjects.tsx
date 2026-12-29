// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { BackupService, HostingService, type RemovedProject } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { removedInterval } from "../../lib/backups.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { useSide } from "../../lib/side.tsx";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** The removed projects that can still be put back; nothing if there are none. */
export function RemovedProjects({ canManage }: { canManage: boolean }) {
  const { resellerId } = useSide();
  const { data, error, refetch } = useQuery(
    BackupService.method.listRemovedProjects,
    { resellerId },
    { refetchInterval: (query) => removedInterval(query.state.data?.projects ?? []) },
  );
  // What leaves the list of accounts, which refreshes often, is in this one.
  const accounts =
    useQuery(HostingService.method.listAccounts, { resellerId }).data?.accounts ?? [];
  const there = accounts.map((a) => `${a.id} ${a.state}`).join();
  // biome-ignore lint/correctness/useExhaustiveDependencies: it is what the refresh is for
  useEffect(() => {
    void refetch();
  }, [there, refetch]);
  const projects = data?.projects ?? [];
  if (!error && projects.length === 0) return null;
  return (
    <Card title="Removed projects">
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        <p className="text-sm text-fg-muted">
          The backups of a removed project are kept for 30 days. Until then, it can be put back as
          it was, with the data of its newest backup.
        </p>
        <ul aria-label="Removed projects" className="divide-y divide-line">
          {projects.map((p) => (
            <Removed key={p.accountId} project={p} canManage={canManage} />
          ))}
        </ul>
      </div>
    </Card>
  );
}

function Removed({ project: p, canManage }: { project: RemovedProject; canManage: boolean }) {
  const { staff } = useSide();
  const transport = useTransport();
  const queries = useQueryClient();
  const stepUp = useStepUp();
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState<"restore" | "delete">();
  const [error, setError] = useState<string>();
  const backups = createClient(BackupService, transport);
  const deleting = p.keptUntil !== undefined && timestampDate(p.keptUntil) <= new Date();

  async function act(what: "restore" | "delete", call: () => Promise<unknown>) {
    setBusy(what);
    setError(undefined);
    try {
      await call();
      setAsking(false);
      await queries.invalidateQueries();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <li className="flex flex-col gap-2 py-3 text-sm">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <p className="font-medium break-words">{p.name}</p>
          <p className="text-xs text-fg-muted">
            Removed {p.server && `from ${p.server} `}
            {formatTime(p.removedAt)}
            {!deleting && ` · Its backups are deleted ${formatTime(p.keptUntil)}`}
          </p>
        </div>
        {canManage && !asking && !deleting && (
          <div className="flex flex-wrap gap-2">
            <Button
              busy={busy === "restore"}
              disabled={busy !== undefined || p.obstacle !== ""}
              aria-label={`Put ${p.name} back`}
              onClick={() =>
                void act("restore", () => backups.restoreProject({ accountId: p.accountId }))
              }
            >
              Put it back
            </Button>
            {staff && (
              <Button
                disabled={busy !== undefined}
                aria-label={`Delete the backups of ${p.name}`}
                onClick={() => setAsking(true)}
              >
                Delete its backups
              </Button>
            )}
          </div>
        )}
      </div>
      {p.backupAt && !deleting && (
        <p className="text-fg-muted">
          Its newest backup is of {formatTime(p.backupAt)}
          {p.place && (
            <>
              , in <span className="font-mono text-xs break-all">{p.place}</span>
            </>
          )}
          .
        </p>
      )}
      {p.backupProblem && (
        <p className="break-words">That backup lacks something. {p.backupProblem}</p>
      )}
      {p.obstacle && <p>{deleting ? p.obstacle : `It cannot be put back now. ${p.obstacle}`}</p>}
      {p.problem && (
        <Notice tone="warning">
          Its backups could not be deleted yet; Innkeeper tries again. {p.problem}
        </Notice>
      )}
      {asking && (
        <Notice tone="warning">
          <div className="flex flex-col gap-3">
            <p>
              All backups of {p.name} are deleted now, in every place that has some. Nothing of it
              can be brought back.
            </p>
            <div className="flex flex-wrap gap-2">
              <Button
                variant="danger"
                busy={busy === "delete"}
                onClick={() =>
                  void act("delete", () =>
                    stepUp(() => backups.deleteRemovedProject({ accountId: p.accountId })),
                  )
                }
              >
                Delete the backups of {p.name}
              </Button>
              <Button onClick={() => setAsking(false)} disabled={busy !== undefined}>
                Keep them
              </Button>
            </div>
          </div>
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}
