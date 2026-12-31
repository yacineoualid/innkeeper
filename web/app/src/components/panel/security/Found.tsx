// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import type { FileAside, FoundFile } from "@innkeeper/api";
import { Button, Card, cx, Dialog, DialogClose, needButton } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { describeFound } from "../../../lib/filechecks.ts";
import { inWords } from "../../../lib/format.ts";
import { whichNight } from "../../../lib/glance.ts";
import { formatBytes } from "../../../lib/nodes.ts";
import { dayIn } from "../../../lib/people.ts";
import { foundTitle } from "../../../lib/security.ts";
import { Opens } from "../../Opens.tsx";
import { SectionLink } from "../ProjectNav.tsx";
import type { FileCheck } from "./useFileCheck.ts";

/** How many of them the lamp has at once. */
const atOnce = 5;

const litLink =
  "inline-flex min-h-11 items-center rounded-md text-sm font-semibold underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-on-lamp disabled:opacity-60";

/** Files that look as if somebody had broken in, on the lamp. */
export function HarmfulFiles({
  files,
  projectName,
  canManage,
  helps,
  of,
}: {
  files: FoundFile[];
  projectName: string;
  canManage: boolean;
  /** Somebody answers here. */
  helps: boolean;
  of: FileCheck;
}) {
  const [all, setAll] = useState(false);
  const shown = all ? files : files.slice(0, atOnce);
  const originals = files.filter((f) => f.original).length;
  const many = files.length > 1;
  return (
    <section
      aria-label="Needs you"
      className="flex flex-col gap-4 rounded-xl border border-transparent bg-lamp px-5 py-5 text-on-lamp sm:px-6"
    >
      <div>
        <h2 className="text-lg font-semibold">{foundTitle(files)}</h2>
        <p className="mt-0.5 max-w-2xl text-sm">
          Somebody can come back through {many ? "them" : "it"}.
          {of.check?.lookedAt && ` Found ${whichNight({ startedAt: of.check.lookedAt })}.`}
          {canManage &&
            ` Set ${many ? "them" : "it"} aside first: your visitors notice nothing, and you can have ${many ? "them" : "it"} back for 90 days.`}
          {canManage &&
            originals > 0 &&
            ` ${originals === files.length ? "The original" : "Where there is an original, it"} takes ${many ? "their" : "its"} place.`}
        </p>
      </div>
      <ul
        aria-label={`Files found in ${projectName}`}
        className="divide-y divide-on-lamp/25 border-t border-on-lamp/25"
      >
        {shown.map((f) => (
          <li key={f.path} className="flex flex-wrap items-center gap-x-4 gap-y-1 py-2.5 text-sm">
            <FileWords file={f} lit />
            {canManage && (
              <span className="flex flex-wrap gap-x-4">
                <button
                  type="button"
                  className={litLink}
                  disabled={of.busy !== undefined}
                  aria-label={`${f.original ? "Put the original back" : "Set aside"}: ${f.path}`}
                  onClick={() => void (f.original ? of.original(f) : of.setAside(f))}
                >
                  {f.original ? "Put the original back" : "Set aside"}
                </button>
                <button
                  type="button"
                  className={litLink}
                  disabled={of.busy !== undefined}
                  aria-label={`It belongs here: ${f.path}`}
                  onClick={() => void of.accept(f)}
                >
                  It belongs here
                </button>
              </span>
            )}
          </li>
        ))}
      </ul>
      {files.length > shown.length && (
        <div>
          <button type="button" className={litLink} onClick={() => setAll(true)}>
            Show the other {files.length - shown.length}
          </button>
        </div>
      )}
      <div className="flex flex-wrap gap-2.5">
        {canManage && (
          <button
            type="button"
            className={needButton}
            disabled={of.busy !== undefined}
            onClick={() => void of.clear(files)}
          >
            {files.length === 1
              ? "Set it aside"
              : files.length === 2
                ? "Set both aside"
                : `Set all ${files.length} aside`}
          </button>
        )}
        {helps && (
          <Link
            to="/panel/help"
            className="inline-flex min-h-11 items-center rounded-md border border-on-lamp/40 px-4 py-2 text-sm font-semibold focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-on-lamp"
          >
            Ask for help
          </Link>
        )}
      </div>
    </section>
  );
}

function FileWords({ file: f, lit = false }: { file: FoundFile; lit?: boolean }) {
  const quiet = lit ? "" : "text-fg-muted";
  return (
    <span className={cx("flex min-w-0 flex-col", lit && "flex-[1_1_18rem]")}>
      <span className="font-semibold break-all">{f.path}</span>
      <span>{describeFound(f)}</span>
      <span className={cx("text-xs", quiet)}>
        {formatBytes(f.sizeBytes)}
        {f.changedAt && `, last changed on ${dayIn(timestampDate(f.changedAt))}`}
      </span>
    </span>
  );
}

/** What closes the hole. A file that is gone does not. */
export function WhatThen({
  projectId,
  files,
}: {
  projectId: string;
  files: readonly { changedAt?: FoundFile["changedAt"] }[];
}) {
  const days = files.flatMap((f) => (f.changedAt ? [timestampDate(f.changedAt).getTime()] : []));
  const first = days.length > 0 ? new Date(Math.min(...days)) : undefined;
  return (
    <Card title="What to do then" description="A file that is gone closes no hole.">
      <ol className="flex list-decimal flex-col gap-2 ps-5 text-sm">
        <li>Update WordPress and all plugins, and remove those that nobody needs.</li>
        <li>
          Look in the site for administrators whom nobody knows, and remove them. Give everybody
          else a new password.
        </li>
        <li>
          Give the{" "}
          <SectionLink projectId={projectId} section="databases">
            database
          </SectionLink>{" "}
          of the site a new password, too.
        </li>
        <li>
          Look for{" "}
          <SectionLink projectId={projectId} section="files" item="ways">
            keys and programs
          </SectionLink>{" "}
          that nobody knows.
        </li>
        <li>
          If there are many files, or something is still wrong, go back to a{" "}
          <SectionLink projectId={projectId} section="backups">
            day before {first ? dayIn(first) : "the first of them came"}
          </SectionLink>
          {first && ", when the first of them came"}. Then update.
        </li>
      </ol>
    </Card>
  );
}

/** Files that are not as their makers published them, with nothing in them that looks harmful. */
export function ChangedFiles({
  files,
  projectName,
  canManage,
  of,
}: {
  files: FoundFile[];
  projectName: string;
  canManage: boolean;
  of: FileCheck;
}) {
  return (
    <ul aria-label={`Changed files in ${projectName}`} className="divide-y divide-line">
      {files.map((f) => (
        <li key={f.path} className="flex flex-col gap-2 py-3">
          <FileWords file={f} />
          {canManage && (
            <div className="flex flex-wrap gap-2">
              <Button
                aria-label={`${f.original ? "Put the original back" : "Set aside"}: ${f.path}`}
                busy={of.busy === f.path}
                disabled={of.busy !== undefined}
                onClick={() => void (f.original ? of.original(f) : of.setAside(f))}
              >
                {f.original ? "Put the original back" : "Set aside"}
              </Button>
              <Button
                variant="ghost"
                aria-label={`It belongs here: ${f.path}`}
                disabled={of.busy !== undefined}
                onClick={() => void of.accept(f)}
              >
                It belongs here
              </Button>
            </div>
          )}
        </li>
      ))}
    </ul>
  );
}

/** What became of files that were found before. */
export function Before({
  projectName,
  canManage,
  of,
}: {
  projectName: string;
  canManage: boolean;
  of: FileCheck;
}) {
  const [open, setOpen] = useState<string>();
  const [asked, setAsked] = useState<FileAside>();
  const { aside, check } = of;
  const accepted = check?.accepted ?? [];
  const unknown = check?.unknown ?? [];
  if (aside.length + accepted.length + unknown.length === 0) return null;
  const part = (name: string, title: string, n: number, children: ReactNode) =>
    n > 0 && (
      <Opens
        title={title}
        says={`${inWords(n)}`}
        open={open === name}
        onToggle={() => setOpen(open === name ? undefined : name)}
      >
        {children}
      </Opens>
    );
  const row = (key: string, path: string, says: string, action: ReactNode) => (
    <li key={key} className="flex flex-wrap items-center justify-between gap-3 py-2">
      <span className="flex min-w-48 flex-1 flex-col">
        <span className="font-medium break-all">{path}</span>
        <span className="text-xs text-fg-muted">{says}</span>
      </span>
      {canManage && action}
    </li>
  );
  return (
    <div className="divide-y divide-line rounded-xl border border-line bg-surface px-5 text-sm">
      {part(
        "aside",
        "Files that are set aside",
        aside.length,
        <ul aria-label={`Files of ${projectName} set aside`} className="divide-y divide-line">
          {aside.map((f) =>
            row(
              f.id,
              f.path,
              `${formatBytes(f.sizeBytes)}${f.at ? `, since ${dayIn(timestampDate(f.at))}` : ""}. ${f.deletedAt ? `It is deleted on ${dayIn(timestampDate(f.deletedAt))}` : ""}`,
              <Button
                aria-label={`Put back: ${f.path}`}
                busy={of.busy === f.id}
                disabled={of.busy !== undefined}
                onClick={() => setAsked(f)}
              >
                Put back
              </Button>,
            ),
          )}
        </ul>,
      )}
      {part(
        "accepted",
        "Files that belong here",
        accepted.length,
        <ul aria-label={`Files that belong in ${projectName}`} className="divide-y divide-line">
          {accepted.map((f) =>
            row(
              f.path,
              f.path,
              `${f.by || "Somebody"} said so${f.at ? ` on ${dayIn(timestampDate(f.at))}` : ""}. It holds until the file changes`,
              <Button
                aria-label={`On the list again: ${f.path}`}
                busy={of.busy === f.path}
                disabled={of.busy !== undefined}
                onClick={() => void of.unaccept(f.path)}
              >
                On the list again
              </Button>,
            ),
          )}
        </ul>,
      )}
      {part(
        "unknown",
        "Plugins and themes that nobody could compare",
        unknown.length,
        <p className="text-fg-muted">
          WordPress.org does not have {unknown.join(", ")}. There, we only look for back doors.
        </p>,
      )}
      <Dialog
        open={asked !== undefined}
        onOpenChange={(to) => !to && setAsked(undefined)}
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
                if (asked) void of.putBack(asked.id, asked.path);
                setAsked(undefined);
              }}
            >
              Put the file back
            </Button>
          </>
        }
      />
    </div>
  );
}
