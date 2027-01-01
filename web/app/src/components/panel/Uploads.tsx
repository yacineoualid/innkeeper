// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { FileService } from "@innkeeper/api";
import { Button } from "@innkeeper/ui";
import { useCallback, useEffect, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  checkFileName,
  joinPath,
  maxTransferBytes,
  sendFile,
  UploadCancelled,
} from "../../lib/files.ts";
import { formatBytes } from "../../lib/nodes.ts";

/** A file to upload, and how far it is. */
export interface Transfer {
  key: number;
  file: File;
  /** The folder it goes to, from the home. */
  dir: string;
  sent: number;
  state: "asking" | "waiting" | "sending" | "done" | "failed" | "cancelled";
  error?: string;
  replace: boolean;
  abort: AbortController;
}

/**
 * The uploads of a project's file manager: one at a time, in the order
 * they were chosen (ADR-0024, decision 6). onUploaded runs after each.
 */
export function useUploads(projectId: string, onUploaded: () => void) {
  const transport = useTransport();
  const [items, setItems] = useState<Transfer[]>([]);
  const nextKey = useRef(0);
  const uploaded = useRef(onUploaded);
  useEffect(() => {
    uploaded.current = onUploaded;
  }, [onUploaded]);

  const update = useCallback((key: number, patch: Partial<Transfer>) => {
    setItems((all) => all.map((t) => (t.key === key ? { ...t, ...patch } : t)));
  }, []);

  const sending = items.some((t) => t.state === "sending");
  const next = sending ? undefined : items.find((t) => t.state === "waiting");
  useEffect(() => {
    if (!next) return;
    update(next.key, { state: "sending" });
    sendFile(
      createClient(FileService, transport),
      { projectId, path: joinPath(next.dir, next.file.name), replace: next.replace },
      next.file,
      (sent) => update(next.key, { sent }),
      next.abort.signal,
    ).then(
      () => {
        update(next.key, { state: "done", sent: next.file.size });
        uploaded.current();
      },
      (e) =>
        update(
          next.key,
          e instanceof UploadCancelled
            ? { state: "cancelled" }
            : { state: "failed", error: errorMessage(e) },
        ),
    );
  }, [next, projectId, transport, update]);

  // Leaving the page would stop the uploads.
  const active = items.some((t) => t.state === "waiting" || t.state === "sending");
  useEffect(() => {
    if (!active) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [active]);

  return {
    items,
    /** Queues files, each for its folder. One whose name is taken there asks before it replaces that. */
    add(files: { file: File; dir: string; taken: boolean }[]) {
      const added = files.map(({ file, dir, taken }): Transfer => {
        let error = checkFileName(file.name);
        if (!error && file.size > maxTransferBytes) {
          error = `This file has ${formatBytes(BigInt(file.size))}: upload files of at most 4 GiB, or use SFTP.`;
        }
        return {
          key: nextKey.current++,
          file,
          dir,
          sent: 0,
          state: error ? "failed" : taken ? "asking" : "waiting",
          error,
          replace: false,
          abort: new AbortController(),
        };
      });
      setItems((all) => [...all, ...added]);
    },
    replace(key: number) {
      update(key, { state: "waiting", replace: true });
    },
    cancel(t: Transfer) {
      t.abort.abort();
      if (t.state !== "sending") update(t.key, { state: "cancelled" });
    },
    clear() {
      setItems((all) => all.filter((t) => t.state === "waiting" || t.state === "sending"));
    },
  };
}

/** The uploads, with their progress and what can be done with each. */
export function UploadList({ uploads }: { uploads: ReturnType<typeof useUploads> }) {
  const { items } = uploads;
  if (items.length === 0) return null;
  const finished = items.some((t) => ["done", "failed", "cancelled"].includes(t.state));
  return (
    <div className="flex flex-col gap-2 rounded-xl border border-line bg-surface p-4">
      <div className="flex items-center justify-between gap-3">
        <h2 className="font-semibold">Uploads</h2>
        {finished && (
          <Button variant="ghost" onClick={uploads.clear}>
            Clear finished
          </Button>
        )}
      </div>
      <ul
        aria-label="Uploads"
        className="flex max-h-80 flex-col divide-y divide-line overflow-y-auto"
      >
        {items.map((t) => (
          <UploadItem key={t.key} transfer={t} uploads={uploads} />
        ))}
      </ul>
    </div>
  );
}

const stateText: Record<Exclude<Transfer["state"], "sending">, string> = {
  asking: "A file of this name is there.",
  waiting: "Waiting",
  done: "Uploaded",
  failed: "Not uploaded",
  cancelled: "Cancelled",
};

function UploadItem({
  transfer: t,
  uploads,
}: {
  transfer: Transfer;
  uploads: ReturnType<typeof useUploads>;
}) {
  const name = t.file.name;
  const total = t.file.size;
  const pct = total === 0 ? 100 : Math.floor((t.sent * 100) / total);
  const progress = `${formatBytes(BigInt(t.sent))} of ${formatBytes(BigInt(total))}`;
  return (
    <li className="flex flex-col gap-1.5 py-2 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="min-w-0">
          <span className="font-medium break-all">{name}</span>{" "}
          <span className="text-xs text-fg-muted">to {t.dir === "" ? "the home" : t.dir}</span>
        </div>
        <div className="flex items-center gap-2">
          <span className={t.state === "failed" ? "text-danger-fg" : "text-fg-muted"}>
            {t.state === "sending" ? progress : stateText[t.state]}
          </span>
          {t.state === "asking" && (
            <>
              <Button onClick={() => uploads.replace(t.key)} aria-label={`Replace ${name}`}>
                Replace
              </Button>
              <Button
                onClick={() => uploads.cancel(t)}
                aria-label={`Keep the ${name} that is there`}
              >
                Keep
              </Button>
            </>
          )}
          {(t.state === "waiting" || t.state === "sending") && (
            <Button variant="ghost" onClick={() => uploads.cancel(t)} aria-label={`Cancel ${name}`}>
              Cancel
            </Button>
          )}
        </div>
      </div>
      {t.state === "sending" && (
        <div
          role="progressbar"
          aria-label={`Uploading ${name}`}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={pct}
          aria-valuetext={progress}
          className="h-1.5 overflow-hidden rounded-full bg-canvas"
        >
          <div className="h-full bg-primary" style={{ width: `${pct}%` }} />
        </div>
      )}
      {t.state === "failed" && t.error && <p className="text-xs text-danger-fg">{t.error}</p>}
    </li>
  );
}
