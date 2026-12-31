// SPDX-License-Identifier: AGPL-3.0-only

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Backup, BackupService, type FileEntry, FileService, FileType } from "@innkeeper/api";
import { Button, More, moreRow } from "@innkeeper/ui";
import { useQuery as useAnyQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { usable } from "../../../lib/backups.ts";
import {
  dataUrl,
  decodeText,
  glimpse,
  isSecret,
  maxEditorBytes,
  maxGlimpseBytes,
  maxPictureBytes,
  maxTransferBytes,
  modeOctal,
  pictureType,
} from "../../../lib/files.ts";
import { formatTime } from "../../../lib/format.ts";
import { thatNight } from "../../../lib/glance.ts";
import { formatBytes } from "../../../lib/nodes.ts";
import { Before } from "./Before.tsx";

export type OneAction = "rename" | "mode" | "delete";

const once = {
  retry: false,
  staleTime: 60_000,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
} as const;

/** One file or folder: what it is, its beginning or its picture, and what one can do with it. */
export function OneFile({
  projectId,
  path,
  entry: e,
  titled,
  says,
  onEdit,
  onDownload,
  onAction,
}: {
  projectId: string;
  path: string;
  entry: FileEntry;
  /** Whether its name is said here: not where it stands above already. */
  titled: boolean;
  /** What else is said of it, such as what is in a folder. */
  says?: string;
  onEdit: () => void;
  onDownload: (isFolder: boolean) => void;
  onAction: (kind: OneAction) => void;
}) {
  const [before, setBefore] = useState(false);
  const backups =
    useQuery(BackupService.method.listBackups, { accountId: projectId }, { ...once }).data
      ?.backups ?? [];
  const folder = e.type === FileType.DIRECTORY;
  const file = e.type === FileType.FILE;
  const link = e.type === FileType.LINK;
  const kept = keptBy(backups, e);
  return (
    <>
      {file && <Look projectId={projectId} path={path} entry={e} />}
      <div>
        {titled && <h2 className="text-lg font-semibold [overflow-wrap:anywhere]">{e.name}</h2>}
        <p className="text-sm text-fg-muted">
          {[
            file && formatBytes(e.size),
            link && (e.linkTarget ? `A link to ${e.linkTarget}` : "A link"),
            says,
            e.modified && `Changed ${formatTime(e.modified)}`,
          ]
            .filter(Boolean)
            .join(". ")}
        </p>
      </div>
      <div className="flex flex-wrap gap-2 [&>*]:flex-[1_1_7rem]">
        {file && !pictureType(e.name) && e.size <= BigInt(maxEditorBytes) && (
          <Button variant="primary" size="md" onClick={onEdit}>
            Edit
          </Button>
        )}
        {file && e.size <= BigInt(maxTransferBytes) && (
          <Button size="md" onClick={() => onDownload(false)}>
            Download
          </Button>
        )}
        {folder && (
          <Button size="md" onClick={() => onDownload(true)}>
            Download it (ZIP)
          </Button>
        )}
      </div>
      <div className="flex flex-col divide-y divide-line border-y border-line text-sm">
        {(file || folder) && backups.some(usable) && (
          <div>
            <button
              type="button"
              aria-expanded={before}
              className={moreRow}
              onClick={() => setBefore(!before)}
            >
              <More title="As it was before">From a backup</More>
            </button>
            {before && (
              <Before projectId={projectId} path={path} backups={backups} folder={folder} />
            )}
          </div>
        )}
        <button type="button" className={moreRow} onClick={() => onAction("rename")}>
          <More title="Rename, or move" />
        </button>
        {!link && (
          <button type="button" className={moreRow} onClick={() => onAction("mode")}>
            <More title="Who may read and change it">{modeOctal(e.mode)}</More>
          </button>
        )}
        <button
          type="button"
          className={`${moreRow} text-danger-fg`}
          onClick={() => onAction("delete")}
        >
          <More title="Delete">{kept}</More>
        </button>
      </div>
    </>
  );
}

/** Whether a backup has it as it is now, in a few words; nothing without backups. */
export function keptBy(backups: Backup[], e: Pick<FileEntry, "type" | "modified">): string {
  const last = backups.find((b) => usable(b) && b.startedAt);
  if (!last?.startedAt || e.type !== FileType.FILE || !e.modified) return "";
  return timestampMs(last.startedAt) > timestampMs(e.modified)
    ? `The copy of ${thatNight(last)} has it`
    : "No backup has it as it is now";
}

/** The beginning of a text, or a picture. Only small files are read for it. */
function Look({
  projectId,
  path,
  entry: e,
}: {
  projectId: string;
  path: string;
  entry: FileEntry;
}) {
  const type = pictureType(e.name);
  const secret = isSecret(e.name);
  const reads =
    e.size > 0n && !secret && e.size <= BigInt(type ? maxPictureBytes : maxGlimpseBytes);
  const files = createClient(FileService, useTransport());
  const { data } = useAnyQuery({
    // Once somebody has changed it, it is another one.
    queryKey: ["look", projectId, path, String(e.modified?.seconds), String(e.size)],
    queryFn: () => files.readFile({ projectId, path, picture: !!type }),
    ...once,
    gcTime: 60_000,
    enabled: reads,
  });
  const [broken, setBroken] = useState(false);
  const shown = useMemo(() => {
    if (!data) return undefined;
    if (type) return { picture: dataUrl(type, data.content) };
    const text = decodeText(data.content);
    return text && { text: glimpse(text.text) };
  }, [data, type]);
  if (secret) {
    return (
      <p className="rounded-md bg-track px-3.5 py-3 text-sm">
        Such files have passwords in them, so what is in it is not shown here.
      </p>
    );
  }
  if (!shown || broken) return null;
  if ("picture" in shown) {
    return (
      <img
        src={shown.picture}
        alt={e.name}
        onError={() => setBroken(true)}
        className="max-h-64 w-full rounded-md bg-track object-contain"
      />
    );
  }
  return shown.text ? (
    <pre className="max-h-60 overflow-hidden rounded-md bg-track p-3.5 font-mono text-xs leading-relaxed whitespace-pre-wrap [overflow-wrap:anywhere]">
      {shown.text}
    </pre>
  ) : null;
}
