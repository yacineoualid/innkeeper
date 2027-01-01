// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { FileService, type Site, type Unpacking, UnpackingState } from "@innkeeper/api";
import { Button, DropZone, Notice, Progress } from "@innkeeper/ui";
import { useQuery as useAnyQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { sendFile, UploadCancelled } from "../../../lib/files.ts";
import { formatBytes } from "../../../lib/nodes.ts";
import {
  checkOwn,
  chosen,
  dropped,
  isStillNew,
  mayBeNew,
  type Own,
  publicFolder,
  type Stage,
  sendOwn,
} from "../../../lib/ownfiles.ts";
import { serverHasSite } from "../../../lib/sites.ts";
import { SectionLink } from "../ProjectNav.tsx";

/** Whether a site has nothing in it yet but the page that says so. Its server is asked once. */
export function useStillNew(site: Site, canManage: boolean) {
  const files = createClient(FileService, useTransport());
  return useAnyQuery({
    queryKey: ["still new", site.id, publicFolder(site)],
    queryFn: () => isStillNew(files, site),
    enabled: canManage && mayBeNew(site) && serverHasSite(site),
    staleTime: 5 * 60_000,
    refetchOnWindowFocus: false,
    retry: false,
  });
}

/** Brings files of somebody's own into a new site: a folder, or a ZIP file (ADR-0081). */
export function BringFiles({ site, onDone }: { site: Site; onDone: () => Promise<unknown> }) {
  const files = createClient(FileService, useTransport());
  const [stage, setStage] = useState<Stage>();
  const [error, setError] = useState<string>();
  const [stop, setStop] = useState<AbortController>();
  const folder = useRef<HTMLInputElement>(null);
  const zip = useRef<HTMLInputElement>(null);
  const unpacking = useQuery(
    FileService.method.readUnpacking,
    { siteId: site.id },
    {
      retry: false,
      refetchOnWindowFocus: false,
      refetchInterval: (query) =>
        query.state.data?.unpacking?.state === UnpackingState.RUNNING ? 1_000 : false,
    },
  );
  const now = unpacking.data?.unpacking;
  const runs = now?.state === UnpackingState.RUNNING;

  // Its end is news for the page: the site has something in it now.
  const ended = useRef(onDone);
  ended.current = onDone;
  const ran = useRef(false);
  useEffect(() => {
    if (runs) ran.current = true;
    else if (ran.current) {
      ran.current = false;
      void ended.current();
    }
  }, [runs]);

  // Whoever leaves while it is sent, stops it.
  const sending = !!stop;
  useEffect(() => {
    if (!sending) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [sending]);

  async function bring(what: Own | Promise<Own>) {
    const abort = new AbortController();
    setStop(abort);
    setError(undefined);
    try {
      const own = await what;
      const wrong = checkOwn(own);
      if (wrong) throw new Error(wrong);
      const path = await sendOwn(
        (path, file, onSent) =>
          sendFile(
            files,
            { projectId: site.projectId, path, replace: false },
            file,
            onSent,
            abort.signal,
          ),
        own,
        setStage,
        abort.signal,
      );
      ran.current = true;
      await files.unpackIntoSite({ siteId: site.id, path });
      const first = await unpacking.refetch();
      // A small one is there by now.
      if (first.data?.unpacking?.state !== UnpackingState.RUNNING) {
        ran.current = false;
        await onDone();
      }
    } catch (e) {
      ran.current = false;
      if (!(e instanceof UploadCancelled) && !abort.signal.aborted) setError(errorMessage(e));
    } finally {
      setStop(undefined);
      setStage(undefined);
    }
  }

  if (stage || runs) {
    const [label, done, all, text]: [string, number, number, string] = runs
      ? [
          "Unpacking",
          now.files,
          now.allFiles,
          `${now.files.toLocaleString("en")} of ${now.allFiles.toLocaleString("en")} files`,
        ]
      : stage?.step === "packing"
        ? ["Packing", stage.done, stage.all, `${stage.done} of ${stage.all} files`]
        : [
            "Sending",
            stage?.done ?? 0,
            stage?.all ?? 0,
            `${formatBytes(BigInt(stage?.done ?? 0))} of ${formatBytes(BigInt(stage?.all ?? 0))}`,
          ];
    return (
      <div className="flex flex-col gap-4 rounded-xl border border-line bg-canvas p-5">
        <Progress label={label} done={done} all={all}>
          {text}
        </Progress>
        <div className="flex flex-wrap items-center justify-between gap-3 text-sm text-fg-muted">
          <span>
            {runs
              ? "Visitors get it once all of it is there. You need not wait."
              : "Leave this page open until it is sent."}
          </span>
          {stop && (
            <Button
              onClick={() => {
                stop.abort();
                setStop(undefined);
              }}
            >
              Stop
            </Button>
          )}
        </div>
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-4">
      {error && <Notice tone="danger">{error}</Notice>}
      {!error && now?.state === UnpackingState.FAILED && (
        <Notice tone="danger" title="Nothing of it is in the site">
          {now.problem}
        </Notice>
      )}
      <DropZone
        title="Drop a folder or a ZIP file here"
        hint="We unpack it, and find the first page by ourselves."
        onDrop={(data) => void bring(dropped(data))}
      >
        <Button variant="primary" onClick={() => zip.current?.click()}>
          Choose a ZIP file
        </Button>
        <Button onClick={() => folder.current?.click()}>Choose a folder</Button>
      </DropZone>
      <input
        ref={zip}
        type="file"
        accept=".zip,application/zip"
        aria-label="A ZIP file with your site"
        tabIndex={-1}
        className="sr-only"
        onChange={(e) => {
          const own = chosen(e.target.files ?? []);
          e.target.value = "";
          void bring(own);
        }}
      />
      <input
        ref={folder}
        type="file"
        // React does not know of it.
        {...{ webkitdirectory: "" }}
        multiple
        aria-label="A folder with your site"
        tabIndex={-1}
        className="sr-only"
        onChange={(e) => {
          const own = chosen(e.target.files ?? []);
          e.target.value = "";
          void bring(own);
        }}
      />
      <p className="text-sm text-fg-muted">
        Or with a program, over SFTP, into <span className="font-mono">{publicFolder(site)}</span>:{" "}
        <SectionLink projectId={site.projectId} section="files">
          how that goes
        </SectionLink>
        .
      </p>
    </div>
  );
}

/** What came of it: where the first page is, and what lies elsewhere or was left out. */
export function WhatCame({ site }: { site: Site }) {
  const { data } = useQuery(
    FileService.method.readUnpacking,
    { siteId: site.id },
    { retry: false, refetchOnWindowFocus: false },
  );
  const now = data?.unpacking;
  if (now?.state !== UnpackingState.DONE) return null;
  return <Came site={site} now={now} />;
}

const list = (names: string[], more = 0) =>
  `${names.slice(0, 5).join(", ")}${names.length + more > 5 ? " and others" : ""}`;

function Came({ site, now }: { site: Site; now: Unpacking }) {
  const files = `${now.files.toLocaleString("en")} ${now.files === 1 ? "file is" : "files are"} there`;
  return (
    <div className="flex flex-col gap-3">
      {now.firstPage ? (
        <p className="text-sm text-fg-muted">
          {files}. Visitors get {now.firstPage} first.
        </p>
      ) : (
        <Notice tone="warning" title="There is no first page in it">
          {files}, but no index.html or index.php. So whoever opens the address sees nothing.{" "}
          <SectionLink projectId={site.projectId} section="files">
            Open its files
          </SectionLink>{" "}
          to give one of them that name.
        </Notice>
      )}
      {now.beside.length > 0 && (
        <p className="text-sm text-fg-muted">
          Visitors do not get to {list(now.beside)}: that lay beside the folder with the first page,
          so it is in <span className="font-mono">sites/{site.name}</span>.
        </p>
      )}
      {now.leftOutCount > 0 && (
        <p className="text-sm text-fg-muted">
          Left out: {list(now.leftOut, now.leftOutCount - now.leftOut.length)}.
        </p>
      )}
    </div>
  );
}
