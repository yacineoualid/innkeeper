// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { BackupService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { restoring } from "../../lib/backups.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";

/**
 * How far a project is that is put back, be it that it was removed or that its server was lost, and what to
 * do if its data does not come (ADR-0028, decision 11).
 */
export function ReturningProject({
  projectId,
  canManage,
}: {
  projectId: string;
  canManage: boolean;
}) {
  const transport = useTransport();
  const queries = useQueryClient();
  const { data } = useQuery(
    BackupService.method.listBackups,
    { accountId: projectId },
    { refetchInterval: 3_000 },
  );
  const [busy, setBusy] = useState<"again" | "release">();
  const [error, setError] = useState<string>();
  const last = data?.restores.find((r) => r.whole);
  const backups = createClient(BackupService, transport);

  async function act(what: "again" | "release", call: () => Promise<unknown>) {
    setBusy(what);
    setError(undefined);
    try {
      await call();
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  const waits = "Until its data is there, its sites are closed to visitors and nothing of it runs.";
  if (!data || (last && restoring(last))) {
    return (
      <Notice tone="info">
        The project is being put back
        {last ? ` from its backup of ${formatTime(last.backupAt)}` : ""}. {waits}
      </Notice>
    );
  }
  return (
    <Notice tone="danger" title="The project's data could not all be put back">
      <div className="flex flex-col gap-3">
        <p className="break-words">
          {last ? last.problem : "Its server was lost, and there is no backup of the project."}
        </p>
        <p>
          {waits} An app that meets an empty database may offer its installer to whoever comes
          first: look at what is there, under Files and Databases, before you let it run.
        </p>
        {canManage && (
          <div className="flex flex-wrap gap-2">
            {last && (
              <Button
                busy={busy === "again"}
                disabled={busy !== undefined}
                onClick={() =>
                  void act("again", () => backups.restoreProject({ accountId: projectId }))
                }
              >
                Try again
              </Button>
            )}
            <Button
              variant="danger"
              busy={busy === "release"}
              disabled={busy !== undefined}
              onClick={() =>
                void act("release", () => backups.releaseProject({ accountId: projectId }))
              }
            >
              Let it run as it is
            </Button>
          </div>
        )}
        {error && <p className="font-medium text-danger-fg">{error}</p>}
      </div>
    </Notice>
  );
}
