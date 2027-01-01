// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { FileCheckService, type FoundFile, type GetFileCheckResponse } from "@innkeeper/api";
import { Badge, Button, Card, Dialog, DialogClose, Notice, Skeleton } from "@innkeeper/ui";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describeFound, looksHarmful } from "../../lib/filechecks.ts";
import { formatTime } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { SectionLink } from "./ProjectNav.tsx";

/** How often a look that goes on is asked about. */
const every = 3000;

/** The files of a project that somebody should look at (ADR-0041). */
export function FileCheckCard({
  projectId,
  projectName,
  canManage,
}: {
  projectId: string;
  projectName: string;
  canManage: boolean;
}) {
  const transport = useTransport();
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
  const [busy, setBusy] = useState<string>();
  const [failed, setFailed] = useState<string>();
  const [done, setDone] = useState<string>();

  const lookedAt = check?.lookedAt ? formatTime(check.lookedAt) : "";
  // The server says that it looks a moment after it was asked.
  if (waiting !== undefined && check && (check.running || waiting !== lastLook(check))) {
    setWaiting(undefined);
  }
  const looking = waiting !== undefined || check?.running === true;

  /** Does something with a file, named by its path. */
  async function act(
    path: string,
    what: (c: ReturnType<typeof client>) => Promise<unknown>,
    said?: string,
  ) {
    setBusy(path);
    setFailed(undefined);
    setDone(undefined);
    try {
      await what(client());
      await refetch();
      setDone(said);
    } catch (e) {
      setFailed(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }
  const client = () => createClient(FileCheckService, transport);

  if (error) {
    return (
      <Card title="Harmful files">
        <Notice tone="danger">{errorMessage(error)}</Notice>
      </Card>
    );
  }
  if (!check) {
    return (
      <Card title="Harmful files">
        <Skeleton className="h-24" />
      </Card>
    );
  }
  const harmful = check.found.some(looksHarmful);
  return (
    <Card
      title="Harmful files"
      actions={
        canManage && (
          <Button
            busy={looking}
            onClick={() => {
              const before = lastLook(check);
              void act("", async (c) => {
                await c.startFileCheck({ projectId });
                setWaiting(before);
              });
            }}
          >
            Look now
          </Button>
        )
      }
    >
      <div className="flex flex-col gap-4 text-sm">
        <p className="text-fg-muted">
          Whoever breaks into a site leaves something behind, to come back later. The server looks
          for that each night. It compares WordPress, plugins and themes with what their makers
          published, and looks for what back doors have in common.
        </p>
        {looking && <p role="status">Looking through the files…</p>}
        {!looking && check.problem && <Notice tone="warning">{check.problem}</Notice>}
        {failed && (
          <Notice tone="danger" title="That did not work">
            {failed}
          </Notice>
        )}
        {done && <Notice tone="success">{done}</Notice>}
        {harmful && (
          <Notice tone="danger" title="Somebody may have broken in">
            <p>A file that is gone closes no hole. Besides, do all of this:</p>
            <ul className="list-disc pl-5">
              <li>Update WordPress and all plugins, and remove those that nobody needs.</li>
              <li>
                Change the passwords: of all administrators of the site, and of its{" "}
                <SectionLink projectId={projectId} section="databases">
                  database
                </SectionLink>
                .
              </li>
              <li>Look in the site for administrators that nobody knows, and remove them.</li>
              <li>
                Look in{" "}
                <SectionLink projectId={projectId} section="files" item="ways">
                  Files
                </SectionLink>{" "}
                for SSH keys that nobody knows.
              </li>
            </ul>
            <p>
              If there are many files, it is safer to put back a{" "}
              <SectionLink projectId={projectId} section="backups">
                backup
              </SectionLink>{" "}
              from before the day on which the first of them came, and then to update.
            </p>
          </Notice>
        )}
        {check.lookedAt && (
          <p>
            {check.found.length === 0
              ? "Nothing was found."
              : `${count(check.found.length + Number(check.more), "file")} should be looked at.`}{" "}
            <span className="text-fg-muted">
              {check.partial
                ? `There was no time for all files on ${lookedAt}.`
                : `The server looked through ${count(Number(check.files), "file")} on ${lookedAt}.`}
            </span>
          </p>
        )}
        {!check.lookedAt && !looking && <p>The server has not looked yet.</p>}
        {check.found.length > 0 && (
          <ul aria-label={`Files found in ${projectName}`} className="divide-y divide-line">
            {check.found.map((f) => (
              <Found
                key={f.path}
                file={f}
                canManage={canManage}
                busy={busy === f.path}
                disabled={busy !== undefined}
                setAside={() =>
                  void act(
                    f.path,
                    (c) => c.setFileAside({ projectId, path: f.path, sha256: f.sha256 }),
                    "The file is set aside. The server keeps it for 90 days.",
                  )
                }
                original={() =>
                  void act(
                    f.path,
                    (c) => c.putOriginalBack({ projectId, path: f.path, sha256: f.sha256 }),
                    `The original of ${f.of} is back. The other file is set aside.`,
                  )
                }
                accept={() =>
                  void act(f.path, (c) =>
                    c.acceptFile({ projectId, path: f.path, sha256: f.sha256 }),
                  )
                }
              />
            ))}
          </ul>
        )}
        {check.more > 0n && (
          <p className="text-fg-muted">
            There are {count(Number(check.more), "file")} besides. They show once some of these are
            dealt with, and the server has looked again.
          </p>
        )}
        {check.unknown.length > 0 && (
          <p className="text-fg-muted">
            Nobody could compare {check.unknown.join(", ")}, as WordPress.org does not have{" "}
            {check.unknown.length === 1 ? "it" : "them"}. There, the server only looks for back
            doors.
          </p>
        )}
        {check.accepted.length > 0 && (
          <Part title="What belongs there">
            <ul aria-label={`Files that belong in ${projectName}`} className="divide-y divide-line">
              {check.accepted.map((f) => (
                <Row
                  key={f.path}
                  path={f.path}
                  text={`${f.by || "Somebody"} said so on ${f.at ? formatTime(f.at) : ""}. It holds until the file changes.`}
                >
                  {canManage && (
                    <Button
                      aria-label={`Put ${f.path} on the list again`}
                      busy={busy === f.path}
                      disabled={busy !== undefined}
                      onClick={() =>
                        void act(f.path, (c) => c.unacceptFile({ projectId, path: f.path }))
                      }
                    >
                      On the list again
                    </Button>
                  )}
                </Row>
              ))}
            </ul>
          </Part>
        )}
        <Aside
          projectId={projectId}
          projectName={projectName}
          canManage={canManage}
          // Asked again whenever something was done.
          state={`${check.found.length} ${check.accepted.length} ${lookedAt}`}
          busy={busy}
          putBack={(id, path) =>
            act(id, (c) => c.putFileBack({ projectId, fileId: id }), `${path} is back.`)
          }
        />
      </div>
    </Card>
  );
}

/** Names a look, to know when another one ended. */
function lastLook(c: GetFileCheckResponse): string {
  return `${c.lookedAt?.seconds ?? 0} ${c.lookedAt?.nanos ?? 0} ${c.problem}`;
}

function count(n: number, what: string): string {
  return `${n.toLocaleString("en")} ${what}${n === 1 ? "" : "s"}`;
}

function Part({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-2 border-t border-line pt-4">
      <h3 className="font-medium">{title}</h3>
      {children}
    </section>
  );
}

function Row({ path, text, children }: { path: string; text: string; children: ReactNode }) {
  return (
    <li className="flex flex-wrap items-center justify-between gap-3 py-2">
      <span className="flex min-w-48 flex-1 flex-col">
        <span className="font-mono break-all">{path}</span>
        <span className="text-xs text-fg-muted">{text}</span>
      </span>
      {children}
    </li>
  );
}

function Found({
  file: f,
  canManage,
  busy,
  disabled,
  setAside,
  original,
  accept,
}: {
  file: FoundFile;
  canManage: boolean;
  busy: boolean;
  disabled: boolean;
  setAside: () => void;
  original: () => void;
  accept: () => void;
}) {
  const harmful = looksHarmful(f);
  return (
    <li className="flex flex-col gap-2 py-3">
      <p className="flex flex-wrap items-center gap-2">
        <span className="font-mono break-all">{f.path}</span>
        <Badge tone={harmful ? "danger" : "warning"}>
          {harmful ? "Looks harmful" : "Look at it"}
        </Badge>
      </p>
      <p>{describeFound(f)}</p>
      <p className="text-xs text-fg-muted">
        {formatBytes(f.sizeBytes)}
        {f.changedAt && `, last changed on ${formatTime(f.changedAt)}`}
      </p>
      {canManage && (
        <div className="flex flex-wrap gap-2">
          {f.original ? (
            <Button
              aria-label={`Put the original of ${f.path} back`}
              busy={busy}
              disabled={disabled}
              onClick={original}
            >
              Put the original back
            </Button>
          ) : (
            <Button
              aria-label={`Set ${f.path} aside`}
              busy={busy}
              disabled={disabled}
              onClick={setAside}
            >
              Set aside
            </Button>
          )}
          <Button
            variant="ghost"
            aria-label={`${f.path} belongs here`}
            disabled={disabled}
            onClick={accept}
          >
            This belongs here
          </Button>
        </div>
      )}
    </li>
  );
}

function Aside({
  projectId,
  projectName,
  canManage,
  state,
  busy,
  putBack,
}: {
  projectId: string;
  projectName: string;
  canManage: boolean;
  state: string;
  busy: string | undefined;
  putBack: (id: string, path: string) => Promise<void>;
}) {
  const { data, error, refetch } = useQuery(
    FileCheckService.method.listFilesAside,
    { projectId },
    { staleTime: 0, retry: false },
  );
  const [seen, setSeen] = useState(state);
  if (seen !== state) {
    setSeen(state);
    void refetch();
  }
  const [asked, setAsked] = useState<{ id: string; path: string }>();
  // A server that is away has said so elsewhere on the page.
  if (error || !data || data.files.length === 0) return null;
  return (
    <Part title="Set aside">
      <ul aria-label={`Files of ${projectName} set aside`} className="divide-y divide-line">
        {data.files.map((f) => (
          <Row
            key={f.id}
            path={f.path}
            text={`${formatBytes(f.sizeBytes)}, set aside on ${f.at ? formatTime(f.at) : ""}. The server deletes it on ${f.deletedAt ? formatTime(f.deletedAt) : ""}.`}
          >
            {canManage && (
              <Button
                aria-label={`Put ${f.path} back`}
                busy={busy === f.id}
                disabled={busy !== undefined}
                onClick={() => setAsked({ id: f.id, path: f.path })}
              >
                Put back
              </Button>
            )}
          </Row>
        ))}
      </ul>
      <Dialog
        open={asked !== undefined}
        onOpenChange={(open) => !open && setAsked(undefined)}
        title="Put this file back?"
        description={`${asked?.path ?? ""} will be where it was. If it is harmful, whoever brought it can use it again.`}
        footer={
          <>
            <DialogClose asChild>
              <Button>Cancel</Button>
            </DialogClose>
            <Button
              variant="danger"
              onClick={() => {
                if (asked) void putBack(asked.id, asked.path).then(() => refetch());
                setAsked(undefined);
              }}
            >
              Put the file back
            </Button>
          </>
        }
      />
    </Part>
  );
}
