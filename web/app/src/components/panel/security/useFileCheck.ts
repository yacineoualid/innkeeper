// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { FileCheckService, type FoundFile, type GetFileCheckResponse } from "@innkeeper/api";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";

/** How often a look that goes on is asked about. */
const every = 3000;

/** Names a look, to know when another one ended. */
const lastLook = (c: GetFileCheckResponse) =>
  `${c.lookedAt?.seconds ?? 0} ${c.lookedAt?.nanos ?? 0} ${c.problem}`;

/** The files of a project that somebody should look at (ADR-0041), and what one can do with them. */
export function useFileCheck(projectId: string) {
  const files = createClient(FileCheckService, useTransport());
  const [waiting, setWaiting] = useState<string>();
  const {
    data: check,
    error,
    refetch,
  } = useQuery(
    FileCheckService.method.getFileCheck,
    { projectId },
    {
      staleTime: 0,
      refetchInterval: (q) => (waiting !== undefined || q.state.data?.running ? every : false),
    },
  );
  const aside = useQuery(
    FileCheckService.method.listFilesAside,
    { projectId },
    { staleTime: 0, retry: false },
  );
  // A path, the ID of a file that is set aside, or "" for more than one.
  const [busy, setBusy] = useState<string>();
  const [failed, setFailed] = useState<string>();
  const [done, setDone] = useState<string>();
  // The server says that it looks a moment after it was asked.
  if (waiting !== undefined && check && (check.running || waiting !== lastLook(check))) {
    setWaiting(undefined);
  }

  /** Does something with a file, named by its path. */
  async function act(at: string, what: () => Promise<unknown>, said?: string) {
    setBusy(at);
    setFailed(undefined);
    setDone(undefined);
    try {
      await what();
      setDone(said);
    } catch (e) {
      setFailed(errorMessage(e));
    } finally {
      await Promise.all([refetch(), aside.refetch()]);
      setBusy(undefined);
    }
  }
  const named = (f: FoundFile) => ({ projectId, path: f.path, sha256: f.sha256 });
  return {
    check,
    error,
    // A server that is away has said so elsewhere on the page.
    aside: aside.data?.files ?? [],
    looking: waiting !== undefined || check?.running === true,
    busy,
    failed,
    done,
    look: () =>
      act("", async () => {
        const before = check && lastLook(check);
        await files.startFileCheck({ projectId });
        setWaiting(before);
      }),
    setAside: (f: FoundFile) =>
      act(
        f.path,
        () => files.setFileAside(named(f)),
        "The file is set aside. The server keeps it for 90 days.",
      ),
    original: (f: FoundFile) =>
      act(
        f.path,
        () => files.putOriginalBack(named(f)),
        `The original of ${f.of} is back. The other file is set aside.`,
      ),
    accept: (f: FoundFile) => act(f.path, () => files.acceptFile(named(f))),
    unaccept: (path: string) => act(path, () => files.unacceptFile({ projectId, path })),
    putBack: (id: string, path: string) =>
      act(id, () => files.putFileBack({ projectId, fileId: id }), `${path} is back.`),
    /** All of them, one after the other. Where there is an original, that takes the place. */
    clear: (all: FoundFile[]) =>
      act(
        "",
        async () => {
          for (const f of all) {
            await (f.original ? files.putOriginalBack(named(f)) : files.setFileAside(named(f)));
          }
        },
        all.length === 1
          ? "The file is set aside. The server keeps it for 90 days."
          : "They are set aside. The server keeps them for 90 days.",
      ),
  };
}

export type FileCheck = ReturnType<typeof useFileCheck>;
