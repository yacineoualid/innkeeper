// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Backup, BackupFileType, BackupService, RestoreItemSchema } from "@innkeeper/api";
import { Button, Notice, SelectField } from "@innkeeper/ui";
import { useState } from "react";
import { usable } from "../../../lib/backups.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { baseName, parentPath, saveLink } from "../../../lib/files.ts";
import { capital, formatTime } from "../../../lib/format.ts";
import { whichNight } from "../../../lib/glance.ts";
import { formatBytes } from "../../../lib/nodes.ts";
import { SectionLink } from "../ProjectNav.tsx";

/** A file or a folder as it was in one of the backups: to look at, and to put in the place of what is there. */
export function Before({
  projectId,
  path,
  backups,
  folder,
}: {
  projectId: string;
  path: string;
  backups: Backup[];
  folder: boolean;
}) {
  const client = createClient(BackupService, useTransport());
  const all = backups.filter((b) => usable(b) && b.startedAt);
  const [id, setId] = useState(all[0]?.id ?? "");
  const [busy, setBusy] = useState<"look" | "back">();
  const [error, setError] = useState<string>();
  const [begun, setBegun] = useState(false);
  // The server reads the backup for it, which takes a second or more.
  const list = useQuery(
    BackupService.method.listBackupFiles,
    { backupId: id, path: parentPath(path) },
    { enabled: id !== "", staleTime: 60_000, retry: false, refetchOnWindowFocus: false },
  );
  const was = list.data?.files.find((f) => f.name === baseName(path));

  async function run(what: "look" | "back", call: () => Promise<unknown>) {
    setBusy(what);
    setError(undefined);
    try {
      await call();
      if (what === "back") setBegun(true);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }
  const look = () =>
    run("look", async () => {
      const link = await client.createBackupDownload({
        backupId: id,
        part: { case: "file", value: path },
      });
      saveLink(link.url);
    });
  const back = () =>
    run("back", () =>
      client.restoreBackup({
        backupId: id,
        inPlace: true,
        items: [create(RestoreItemSchema, { item: { case: "file", value: path } })],
      }),
    );

  if (begun) {
    return (
      <p role="status" className="pb-4">
        It is being put back. That takes a minute or so, and stands under{" "}
        <SectionLink projectId={projectId} section="backups">
          Backups
        </SectionLink>
        .
      </p>
    );
  }
  return (
    <div className="flex flex-col gap-3 pb-4">
      <SelectField
        label="As it was"
        value={id}
        onChange={(e) => {
          setId(e.target.value);
          setError(undefined);
        }}
      >
        {all.map((b) => (
          <option key={b.id} value={b.id}>
            {capital(whichNight(b))}
          </option>
        ))}
      </SelectField>
      <p role="status" className="text-fg-muted">
        {list.isPending
          ? "We look into the backup…"
          : list.error
            ? errorMessage(list.error)
            : !was
              ? "It was not there then."
              : was.type === BackupFileType.FOLDER
                ? "It was there then."
                : `It had ${formatBytes(was.size)} then${was.modifiedAt ? `, and was from ${formatTime(was.modifiedAt)}` : ""}.`}
      </p>
      {was && (
        <>
          <p>
            What is there now goes:{" "}
            {folder
              ? "the folder is as it was then, with nothing newer in it"
              : "the file is as it was then"}
            . A backup of how it is now is made first, and kept for 7 days.
          </p>
          <div className="flex flex-wrap gap-2">
            <Button busy={busy === "back"} disabled={!!busy} onClick={() => void back()}>
              Put it back
            </Button>
            <Button
              variant="ghost"
              busy={busy === "look"}
              disabled={!!busy}
              onClick={() => void look()}
            >
              {folder ? "Download it as it was (ZIP)" : "Download it as it was"}
            </Button>
          </div>
        </>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}
