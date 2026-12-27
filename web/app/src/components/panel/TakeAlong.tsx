// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Backup, BackupService, BackupState } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { goesOn, usable } from "../../lib/backups.ts";
import { errorMessage } from "../../lib/errors.ts";
import { saveLink } from "../../lib/files.ts";
import { formatTime } from "../../lib/format.ts";

/**
 * All of a project as one file, for whoever goes elsewhere or wants to have it at home (ADR-0052,
 * decision 26). It is made from the newest backup.
 */
export function TakeAlong({ backups, canManage }: { backups: Backup[]; canManage: boolean }) {
  const client = createClient(BackupService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const newest = backups.find(usable);
  const running = backups.some(goesOn);

  async function download() {
    if (!newest) return;
    setBusy(true);
    setError(undefined);
    try {
      const link = await client.createBackupDownload({
        backupId: newest.id,
        part: { case: "all", value: true },
      });
      saveLink(link.url);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card
      title="Take everything along"
      description="One file with all that is yours here: the websites and other files, databases as SQL, every email, the domains’ DNS records, and how all of it is set. It costs nothing, and you can do it whenever you like."
    >
      <div className="flex flex-col gap-4">
        <p className="text-sm">
          {newest
            ? `It is made from the newest backup, of ${formatTime(newest.startedAt ?? newest.createdAt)}.`
            : "It is made from a backup, and there is none yet."}{" "}
          {running
            ? "A new one is being made."
            : canManage &&
              (newest
                ? "If something has changed since then, choose Back up now above first."
                : "Choose Back up now above first.")}
        </p>
        {newest?.state === BackupState.INCOMPLETE && (
          <Notice tone="warning">
            Something is missing in this backup, as the list above says. It is missing in the file,
            too.
          </Notice>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        <div>
          <Button variant="primary" disabled={!newest} busy={busy} onClick={download}>
            Download everything
          </Button>
        </div>
        <p className="text-sm text-fg-muted">
          It is a ZIP archive, and large if the project is. Open README.html in it first: it says
          what is where, and how another host takes it over.
        </p>
      </div>
    </Card>
  );
}
